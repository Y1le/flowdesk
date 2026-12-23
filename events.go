package main

import (
	"context"
	"database/sql"
	"github.com/gorilla/websocket"
	"log"
	"net/http"
	"time"
)

// The stream is an invalidation hint only. Clients load authorized snapshots
// after reconnect and at a periodic checkpoint, even if Redis is unavailable.
func (a *App) changed(project string) {
	if a.cache == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_ = a.cache.Publish(ctx, "desk:"+project, "sync").Err()
}
func (a *App) socket(w http.ResponseWriter, r *http.Request) {
	s, e := a.scope(r)
	if e != nil {
		respond(w, nil, e)
		return
	}
	if a.cache == nil {
		respond(w, nil, problem(503, "Realtime offline"))
		return
	}
	u := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	c, e := u.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sub := a.cache.Subscribe(ctx, "desk:"+s.Project)
	defer sub.Close()
	c.SetReadLimit(512)
	c.SetReadDeadline(time.Now().Add(65 * time.Second))
	c.SetPongHandler(func(string) error { return c.SetReadDeadline(time.Now().Add(65 * time.Second)) })
	go func() {
		defer cancel()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	recv := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if e = c.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)); e != nil {
				return
			}
		case _, ok := <-recv:
			if !ok {
				return
			}
		}
		if _, e = a.scope(r); e != nil {
			return
		}
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if e = c.WriteMessage(websocket.TextMessage, []byte("sync")); e != nil {
			return
		}
	}
}
func (a *App) drain(ctx context.Context) error {
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, `DELETE FROM changes WHERE id IN (SELECT id FROM changes ORDER BY id LIMIT 200 FOR UPDATE SKIP LOCKED) RETURNING project_id`)
	if e != nil {
		return e
	}
	projects := map[string]bool{}
	for rows.Next() {
		var p string
		if e = rows.Scan(&p); e != nil {
			rows.Close()
			return e
		}
		projects[p] = true
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for p := range projects {
		if e = a.cache.Publish(ctx, "desk:"+p, "sync").Err(); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (a *App) worker(ctx context.Context) {
	go a.stageAIWorker(ctx)
	go a.botWorker(ctx)
	go a.channelBotWorker(ctx)
	go a.openWorker(ctx)
	go a.analysisAIWorker(ctx)
	go a.digestWorker(ctx)
	go a.campaignWorker(ctx)
	go a.alertWorker(ctx)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	purge := time.NewTicker(15 * time.Minute)
	defer purge.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			limited, cancel := context.WithTimeout(ctx, 3*time.Second)
			e := a.drain(limited)
			cancel()
			if e != nil && e != sql.ErrTxDone && !failed {
				log.Print("Realtime outbox unavailable, retrying")
			}
			failed = e != nil
		case <-purge.C:
			if _, err := a.db.ExecContext(ctx, "DELETE FROM auth_sessions WHERE expires_at<now(); DELETE FROM invites WHERE expires_at<now()"); err != nil {
				log.Print("session cleanup failed")
			}
		}
	}
}
