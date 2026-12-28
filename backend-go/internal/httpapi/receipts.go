package httpapi

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

type receipt struct {
	ID        string `json:"id"`
	Number    int64  `json:"receiptNumber"`
	Amount    int64  `json:"amountPaise"`
	Mandal    string `json:"mandalName"`
	Festival  string `json:"festivalName"`
	Donor     string `json:"donorName"`
	Mode      string `json:"paymentMode"`
	Issued    string `json:"issuedDate"`
	Cancelled bool   `json:"cancelled"`
}

func (v receipt) Rupees() string { return fmt.Sprintf("%d.%02d", v.Amount/100, v.Amount%100) }

// Public links use a server-generated opaque ID, never a per-festival counter.
func (a *api) receipt(r *http.Request) (receipt, error) {
	var out receipt
	id := r.PathValue("id")
	if !strings.HasPrefix(id, "vrg_") || len(id) < 16 || len(id) > 128 {
		return out, pgx.ErrNoRows
	}
	err := a.pool.QueryRow(r.Context(), `SELECT d.id,d.receipt_number,d.amount_paise,m.name,f.name,
   d.donor_name,d.payment_mode,d.created_at::date::text,d.cancelled_at IS NOT NULL
   FROM donations d JOIN festivals f ON f.id=d.festival_id JOIN mandals m ON m.id=f.mandal_id
   WHERE d.id=$1 AND m.deleted_at IS NULL`, id).Scan(&out.ID, &out.Number, &out.Amount, &out.Mandal, &out.Festival, &out.Donor, &out.Mode, &out.Issued, &out.Cancelled)
	return out, err
}
func (a *api) publicReceipt(r *http.Request, _ string) (any, error) {
	v, err := a.receipt(r)
	if errors.Is(err, pgx.ErrNoRows) || v.Cancelled {
		return nil, &problem{404, "NOT_FOUND", "Receipt not found."}
	}
	return v, err
}
func (a *api) receiptPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	if !a.receiptLimit.allowHost(r.RemoteAddr, 120) {
		http.Error(w, "Try again later.", 429)
		return
	}
	v, err := a.receipt(r)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Receipt unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = receiptHTML.Execute(w, v)
}

var receiptHTML = template.Must(template.New("receipt").Parse(`<!doctype html>
<html lang="mr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>पावती · Receipt #{{.Number}}</title>
<style>
body{font:1rem/1.5 system-ui,sans-serif;margin:0;background:#faf7f0;color:#2f2622}
main{margin:3rem auto;max-width:28rem;padding:2rem;background:white;border-top:5px solid #bf4a15}
h1{font-size:1.4rem;margin:0}h2{font-size:2rem;margin:1rem 0}
small{color:#705c52}strong{color:#ad2517}dl{border-top:1px dashed #ccb9a6}
dt{color:#705c52;font-size:.86rem;margin-top:1rem}dd{margin:0;overflow-wrap:anywhere}
@media print{main{margin:auto;border:none}}
</style></head><body><main><h1>{{.Mandal}}</h1>{{.Festival}}
<p><small>वर्गणी पावती · Donation receipt #{{.Number}}</small></p>
{{if .Cancelled}}<strong>रद्द · CANCELLED</strong>{{end}}
<h2>₹{{.Rupees}}</h2><dl><dt>देणगीदार · Donor</dt><dd>{{.Donor}}</dd>
<dt>दिनांक · Date</dt><dd>{{.Issued}}</dd><dt>भरणा प्रकार · Payment method</dt><dd>{{.Mode}}</dd></dl>
</main></body></html>`))
