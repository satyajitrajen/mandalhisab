// Package jobs holds work that no request waits for.
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"mandalhisab/internal/identity"
	"mandalhisab/internal/push"
)

type Pusher interface {
	Send(context.Context, push.Message) error
}

type Worker struct {
	Pool *pgxpool.Pool
	Push Pusher // nil when Firebase is not configured
}

// Run works until ctx ends. Several servers can run it at the same time.
func (w Worker) Run(ctx context.Context) {
	w.clean(ctx)
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	often := time.NewTicker(5 * time.Second)
	defer often.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-hourly.C:
			w.clean(ctx)
		case <-often.C:
			if w.Push == nil {
				continue
			}
			if err := w.Deliver(ctx); err != nil && ctx.Err() == nil {
				slog.Error("push delivery failed", "error", err)
			}
		}
	}
}

func (w Worker) clean(ctx context.Context) {
	n, err := (identity.Service{Pool: w.Pool}).PurgeDue(ctx)
	if n > 0 {
		slog.Info("deleted accounts", "count", n)
	}
	if err == nil {
		_, err = w.Pool.Exec(ctx, "DELETE FROM notifications WHERE created_at<now()-interval '180 days'")
	}
	if err == nil {
		_, err = w.Pool.Exec(ctx, "DELETE FROM sessions WHERE refresh_until<now()")
	}
	if err != nil && ctx.Err() == nil {
		slog.Error("cleanup failed", "error", err)
	}
}

type item struct {
	ID, Title, Body, Kind, Reference, Mandal, Festival, Token string
}

// Deliver claims before sending: a crash can lose a push, never repeat one.
// The message itself stays in the app's notification list either way.
func (w Worker) Deliver(ctx context.Context) error {
	rows, err := w.Pool.Query(ctx, `WITH claimed AS (UPDATE notifications SET push_claimed_at=now() WHERE id IN
  (SELECT id FROM notifications WHERE push_claimed_at IS NULL AND created_at>now()-interval '1 hour' ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED)
 RETURNING *)
 SELECT c.id,c.title,c.body,c.kind,c.reference_id,c.mandal_id,c.festival_id,d.token
 FROM claimed c JOIN sessions s ON s.account_id=c.account_id AND s.refresh_until>now() JOIN device_tokens d ON d.session_hash=s.access_hash`)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		return err
	}
	var failed error
	for _, v := range items {
		if err := w.send(ctx, push.Message{Token: v.Token, Title: v.Title, Body: v.Body, Data: map[string]string{"type": v.Kind, "referenceId": v.Reference,
			"notificationId": v.ID, "mandalId": v.Mandal, "festivalId": v.Festival}}); err != nil {
			failed = err
		}
	}
	return failed
}

func (w Worker) send(ctx context.Context, m push.Message) error {
	err := w.Push.Send(ctx, m)
	if errors.Is(err, push.ErrUnregistered) {
		_, err = w.Pool.Exec(ctx, "DELETE FROM device_tokens WHERE token=$1", m.Token)
	}
	return err
}

// Broadcast sends one message to every signed-in device.
func (w Worker) Broadcast(ctx context.Context, m push.Message, dryRun bool) (sent, failed int, err error) {
	rows, err := w.Pool.Query(ctx, "SELECT token FROM device_tokens JOIN sessions ON access_hash=session_hash WHERE refresh_until>now() ORDER BY token")
	if err != nil {
		return 0, 0, err
	}
	tokens, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || dryRun {
		return len(tokens), 0, err
	}
	for _, t := range tokens {
		m.Token = t
		if w.send(ctx, m) != nil {
			failed++
		} else {
			sent++
		}
	}
	return sent, failed, ctx.Err()
}
