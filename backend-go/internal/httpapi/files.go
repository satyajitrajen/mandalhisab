package httpapi

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/finance"
	"mandalhisab/internal/identity"
)

const billMax, imageMax = 5 << 20, 1 << 20

var badFile = &problem{422, "INVALID_FILE", "Choose a PNG or JPEG image, or a PDF for bills, within the size limit."}

// upload reads the raw body. The type comes from the content, never a header.
func (a *api) upload(max int64, side int, types []string, save func(*http.Request, string, finance.File) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		uid, err := a.auth.Resolve(r.Context(), bearer(r))
		if err == nil {
			if _, ok := a.uploadLimit.reserve(uid, 20); !ok {
				err = rateLimit
			}
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		// A photo on a slow phone connection outlasts the normal request limit.
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(90 * time.Second))
		_ = rc.SetWriteDeadline(time.Now().Add(120 * time.Second))
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
		kind := http.DetectContentType(raw)
		if err != nil || !slices.Contains(types, kind) {
			a.fail(w, r, badFile)
			return
		}
		if kind != "application/pdf" {
			c, _, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || c.Width < 1 || c.Height < 1 || c.Width > side || c.Height > side {
				a.fail(w, r, badFile)
				return
			}
		}
		out, err := save(r, uid, finance.File{Type: kind, Content: raw})
		if err != nil {
			a.fail(w, r, financeError(err))
			return
		}
		writeData(w, out)
	}
}

// download checks membership and reads the file in the same query.
func (a *api) download(query string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, err := a.auth.Resolve(r.Context(), bearer(r))
		var kind string
		var raw []byte
		if err == nil {
			parent := r.PathValue("festival")
			if parent == "" {
				parent = r.PathValue("mandal")
			}
			args := []any{parent, uid}
			if id := r.PathValue("id"); id != "" {
				args = append(args, id)
			}
			err = a.pool.QueryRow(r.Context(), query, args...).Scan(&kind, &raw)
			if errors.Is(err, pgx.ErrNoRows) {
				err = financeError(finance.NotFound)
			}
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = w.Write(raw)
	}
}

const filePeople = ` JOIN mandals m ON m.id=v.mandal_id JOIN memberships x ON x.mandal_id=m.id AND x.account_id=$2 AND x.active
 WHERE m.deleted_at IS NULL AND m.paid_through>=current_date`

func (a *api) registerFiles(mux *http.ServeMux) {
	s := finance.Service{Pool: a.pool}
	images := []string{"image/png", "image/jpeg"}
	attach := func(bill bool) func(*http.Request, string, finance.File) (any, error) {
		return func(r *http.Request, uid string, f finance.File) (any, error) {
			return s.Attach(r.Context(), finance.Actor{User: uid, Festival: r.PathValue("festival")}, r.PathValue("id"), bill, f)
		}
	}
	const one = "/api/v2/festivals/{festival}/"
	mux.Handle("PUT "+one+"expenses/{id}/bill", a.upload(billMax, 10000, append(images, "application/pdf"), attach(true)))
	mux.Handle("PUT "+one+"donations/{id}/signature", a.upload(imageMax, 4000, images, attach(false)))
	mux.Handle("GET "+one+"expenses/{id}/bill", a.download(`SELECT v.content_type,v.content FROM expenses e JOIN files v ON v.id=e.bill_file`+
		filePeople+` AND e.festival_id=$1 AND e.id=$3 AND x.role IN ('ADMIN','SUPER_ADMIN','TREASURER')`))
	mux.Handle("GET "+one+"donations/{id}/signature", a.download(`SELECT v.content_type,v.content FROM donations d JOIN files v ON v.id=d.signature_file`+
		filePeople+` AND d.festival_id=$1 AND d.id=$3 AND (x.role IN ('ADMIN','SUPER_ADMIN','TREASURER') OR x.role='COLLECTOR' AND d.collector_id=$2)`))
	mux.Handle("GET /api/v2/mandals/{mandal}/logo", a.download(`SELECT v.content_type,v.content FROM mandals o JOIN files v ON v.id=o.logo_file`+filePeople+` AND o.id=$1`))
	mux.Handle("PUT /api/v2/mandals/{mandal}/logo", a.upload(imageMax, 2048, images, func(r *http.Request, uid string, f finance.File) (any, error) {
		return a.memberHandler(func(r *http.Request, s memberScope) (any, error) {
			ctx := r.Context()
			var old *string
			if err := s.QueryRow(ctx, "SELECT logo_file FROM mandals WHERE id=$1", s.mandal).Scan(&old); err != nil {
				return nil, err
			}
			id := "fil_" + identity.Token()
			if _, err := s.Exec(ctx, "INSERT INTO files(id,mandal_id,content_type,content,created_by) VALUES($1,$2,$3,$4,$5)", id, s.mandal, f.Type, f.Content, uid); err != nil {
				return nil, err
			}
			if _, err := s.Exec(ctx, "UPDATE mandals SET logo_file=$2 WHERE id=$1", s.mandal, id); err != nil {
				return nil, err
			}
			if old != nil {
				if _, err := s.Exec(ctx, "DELETE FROM files WHERE id=$1", old); err != nil {
					return nil, err
				}
			}
			return map[string]bool{"hasLogo": true}, nil
		})(r, uid)
	}))
}
