package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type openTransport func(*http.Request) (*http.Response, error)

func (f openTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestOpenPlatform(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	p := &openPlatform{App: a, key: bytes.Repeat([]byte{2}, 32), approved: []string{"https://crm.example.invalid/events", "https://desk.example.invalid/events"}}
	c := openConfig{"Demo", true, []string{"contacts", "events"}, []openHook{{"CRM", p.approved[0], []string{"message.received"}, true}, {"Every", p.approved[1], []string{}, true}}, 0}
	req := func(id, action string, body any) *http.Request {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		r.SetPathValue("client", id)
		r.SetPathValue("action", action)
		return r
	}
	_, err := p.save(req("", "", c), Scope{s.Project, s.User, "agent"})
	chatStatus(t, err, 403)
	c.Hooks[0].Destination = "http://localhost:1111/test"
	_, err = p.save(req("", "", c), s)
	chatStatus(t, err, 400)
	c.Hooks[0].Destination = p.approved[0]
	v, err := p.save(req("", "", c), s)
	chatMust(t, err)
	tokens := v.(result)
	id, secret, notify := tokens["id"].(string), tokens["secret"].(string), tokens["webhook_secret"].(string)
	if secret == notify {
		t.Fatal("shared credentials")
	}
	key, tok := testChatVisitor(t, a, s)
	_, err = a.widgetPost(chatReq("", key, tok, `{"body":"do not leak","client_id":"incoming-a"}`))
	chatMust(t, err)
	_, err = a.db.Exec("UPDATE chat_contacts SET name='Visible',note='secret note' WHERE project_id=$1", s.Project)
	chatMust(t, err)
	k, tok2 := testChatVisitor(t, a, other)
	_, err = a.widgetPost(chatReq("", k, tok2, `{"body":"private","client_id":"incoming-b"}`))
	chatMust(t, err)
	mux := http.NewServeMux()
	p.routes(mux)
	read := func(resource, nonce, sec string, offset int64, status int) string {
		r := httptest.NewRequest("GET", "/api/open/v1/"+resource, nil)
		stamp := fmt.Sprint(time.Now().Unix() + offset)
		r.Header.Set("X-App-ID", id)
		r.Header.Set("X-Timestamp", stamp)
		r.Header.Set("X-Nonce", nonce)
		r.Header.Set("X-Signature", openMAC([]byte(sec), "GET\n"+r.URL.RequestURI()+"\n"+stamp+"\n"+nonce))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("read %d want %d %s", w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	n := newID()
	body := read("contacts", n, secret, 0, 200)
	if strings.Contains(body, "Mina") || strings.Contains(body, "secret note") || !strings.Contains(body, "Visible") {
		t.Fatal("scope")
	}
	read("contacts", n, secret, 0, 409)
	read("messages", newID(), secret, 0, 403)
	read("contacts", newID(), secret, -600, 401)
	read("contacts", newID(), "bad", 0, 401)
	var seen []string
	p.transport = openTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if openMAC([]byte(notify), r.Header.Get("X-Timestamp")+"\n"+string(b)) != r.Header.Get("X-Signature") || strings.Contains(string(b), "leak") {
			t.Fatal("signature or content")
		}
		var obj map[string]any
		chatMust(t, json.Unmarshal(b, &obj))
		if obj["project"] != s.Project || obj["group"] == "CRM" && obj["event"] != "message.received" {
			t.Fatal(obj)
		}
		seen = append(seen, obj["event_id"].(string))
		status := 200
		if len(seen) == 1 {
			status = 503
		}
		return &http.Response{StatusCode: status, Body: http.NoBody}, nil
	})
	for range 3 {
		ok, e := p.deliver(t.Context())
		chatMust(t, e)
		if !ok {
			t.Fatal("missing event")
		}
	}
	if ok, e := p.deliver(t.Context()); ok || e != nil {
		t.Fatal("unexpected queue")
	}
	_, err = a.db.Exec("UPDATE open_deliveries SET due=now() WHERE state='retry'")
	chatMust(t, err)
	_, err = p.deliver(t.Context())
	chatMust(t, err)
	if len(seen) != 4 || seen[0] != seen[3] {
		t.Fatal("retry must keep event ID", seen)
	}
	data, e := p.list(req("", "", nil), s)
	chatMust(t, e)
	raw, _ := json.Marshal(data)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), notify) {
		t.Fatal("secret leaked")
	}
	_, err = p.change(req(id, "rotate", result{"version": 1}), other)
	chatStatus(t, err, 409)
	v, err = p.change(req(id, "rotate", result{"version": 1}), s)
	chatMust(t, err)
	read("contacts", newID(), secret, 0, 401)
	secret = v.(result)["secret"].(string)
	read("contacts", newID(), secret, 0, 200)
	c.Version = 1
	_, err = p.save(req(id, "", c), s)
	chatStatus(t, err, 409)
	c.Version = 2
	c.Hooks[1].Enabled = false
	_, err = p.save(req(id, "", c), s)
	chatMust(t, err)
	tx, err := a.db.Begin()
	chatMust(t, err)
	for _, e := range openEvents {
		chatMust(t, openProviderEvent(t.Context(), tx, s.Project, e, "subject", "id-1"))
	}
	chatMust(t, tx.Commit())
	_, err = p.change(req(id, "disable", result{"version": 3}), s)
	chatMust(t, err)
	read("contacts", newID(), secret, 0, 401)
	var cancelled int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM open_deliveries WHERE state='cancelled'").Scan(&cancelled))
	if cancelled != 1 {
		t.Fatal("paused group or revocation", cancelled)
	}
}
