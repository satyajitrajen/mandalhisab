package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
	"mandalhisab/internal/input"
)

func (a *api) registerNotifications(mux *http.ServeMux) {
	mux.Handle("GET /api/v2/notifications", a.endpoint(a.notifications, true))
	mux.Handle("POST /api/v2/notifications/read-all", a.endpoint(a.readNotifications, true))
	mux.Handle("PATCH /api/v2/notifications/{id}/read", a.endpoint(a.readNotifications, true))
	mux.Handle("PUT /api/v2/devices/token", a.endpoint(func(r *http.Request, _ string) (any, error) {
		// Older app builds send the same value under both names.
		var b struct{ DeviceToken, Token, Platform string }
		if decode(r, &b) != nil {
			return nil, invalid
		}
		if b.DeviceToken == "" {
			b.DeviceToken = b.Token
		}
		if m := input.Text(b.DeviceToken, 1, 4096); m != "" {
			return nil, reject(input.Issues{{Field: "deviceToken", Issue: m}})
		}
		switch b.Platform {
		case "android", "ios", "web", "windows", "macos", "linux", "fuchsia":
		default:
			return nil, reject(input.Issues{{Field: "platform", Issue: "Choose a listed platform."}})
		}
		return struct{}{}, a.auth.RegisterDevice(r.Context(), bearer(r), b.DeviceToken, b.Platform)
	}, true))
}

// People stop seeing a mandal's messages when they leave it.
const visible = ` FROM notifications n JOIN memberships x ON x.mandal_id=n.mandal_id AND x.account_id=n.account_id AND x.active
 JOIN mandals m ON m.id=n.mandal_id AND m.deleted_at IS NULL WHERE n.account_id=$1`

func (a *api) notifications(r *http.Request, uid string) (any, error) {
	q := r.URL.Query()
	page, limit := 1, 30
	var err error
	if q.Has("page") {
		if page, err = strconv.Atoi(q.Get("page")); err != nil || page < 1 || page > 10000 {
			return nil, invalid
		}
	}
	if q.Has("limit") {
		if limit, err = strconv.Atoi(q.Get("limit")); err != nil || limit < 1 || limit > 100 {
			return nil, invalid
		}
	}
	var unread int
	if err = a.pool.QueryRow(r.Context(), "SELECT count(*)"+visible+" AND n.read_at IS NULL", uid).Scan(&unread); err != nil {
		return nil, err
	}
	rows, err := a.pool.Query(r.Context(), `SELECT json_build_object('id',n.id,'title',n.title,'body',n.body,'type',n.kind,'referenceId',n.reference_id,
 'mandalId',n.mandal_id,'festivalId',n.festival_id,'isRead',n.read_at IS NOT NULL,'createdAt',n.created_at)`+visible+
		` AND ($2 OR n.read_at IS NULL) ORDER BY n.created_at DESC,n.id LIMIT $3 OFFSET $4`, uid, q.Get("unread") != "true", limit, (page-1)*limit)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	return map[string]any{"unread": unread, "items": items}, err
}

func (a *api) readNotifications(r *http.Request, uid string) (any, error) {
	id := r.PathValue("id")
	tag, err := a.pool.Exec(r.Context(), "UPDATE notifications SET read_at=coalesce(read_at,now()) WHERE account_id=$1 AND ($2='' OR id=$2) AND ($2<>'' OR read_at IS NULL)", uid, id)
	if err == nil && id != "" && tag.RowsAffected() == 0 {
		err = &problem{404, "NOT_FOUND", "Notification not found."}
	}
	return map[string]int64{"count": tag.RowsAffected()}, err
}
