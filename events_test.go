package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

// A closed Redis client induces a publish failure without touching a live server.
func TestWorkerRetryAndProjectEvents(t *testing.T) {
	a := testApp(t)
	dsn := os.Getenv("TEST_REDIS_URL")
	if dsn == "" {
		t.Skip("TEST_REDIS_URL required")
	}
	opts, err := redis.ParseURL(dsn)
	if err != nil {
		t.Fatal("invalid test Redis URL")
	}
	s := testProject(t, a)
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 0; i < 2; i++ {
		if err = signal(tx, s.Project); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	pending := func(want int) {
		t.Helper()
		var n int
		if err := a.db.QueryRow("SELECT count(*) FROM changes WHERE project_id=$1", s.Project).Scan(&n); err != nil || n != want {
			t.Fatalf("outbox %d, want %d: %v", n, want, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	a.cache = redis.NewClient(opts)
	a.cache.Close()
	if err = a.drain(ctx); err == nil {
		t.Fatal("expected failed publish")
	}
	pending(2)
	a.cache = redis.NewClient(opts)
	defer a.cache.Close()
	srv := httptest.NewServer(a.handler(nil))
	defer srv.Close()
	session := newID() + newID()
	if _, err = a.db.Exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(session), s.User); err != nil {
		t.Fatal(err)
	}
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/projects/" + s.Project + "/events"
	headers := http.Header{"Cookie": {"desk_session=" + session}, "Origin": {srv.URL}}
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, url, headers)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	channel := "desk:" + s.Project
	for {
		counts, e := a.cache.PubSubNumSub(ctx, channel).Result()
		if e != nil {
			t.Fatal(e)
		}
		if counts[channel] == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("project subscription was not established")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err = a.drain(ctx); err != nil {
		t.Fatal(err)
	}
	pending(0)
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := ws.ReadMessage()
	if err != nil || string(msg) != "sync" {
		t.Fatalf("expected an invalidation without business data: %v", err)
	}
	if _, err = a.db.Exec("DELETE FROM members WHERE user_id=$1 AND project_id=$2", s.User, s.Project); err != nil {
		t.Fatal(err)
	}
	if err = a.cache.Publish(ctx, channel, "sync").Err(); err != nil {
		t.Fatal(err)
	}
	_, _, err = ws.ReadMessage()
	if _, ok := err.(*websocket.CloseError); !ok {
		t.Fatalf("expected disconnect after revocation: %v", err)
	}
}
