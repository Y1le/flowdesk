package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestDiversionVisits(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	active := true
	svc := &diversionService{App: a, accounts: func(ctx context.Context, p string) ([]diversionTarget, error) {
		if p != s.Project {
			return nil, nil
		}
		out := []diversionTarget{{"second", "Two", "https://wa.me/222"}}
		if active {
			out = append(out, diversionTarget{"first", "One", "https://wa.me/111"})
		}
		return out, nil
	}, country: func(*http.Request) string { return "CN" }}
	write := func(scope Scope, id string, ver int, on bool, targets string) (string, int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"name":"Campaign","version":%d,"enabled":%t,"targets":%s}`, ver, on, targets)))
		r.SetPathValue("link", id)
		v, e := svc.save(r, scope)
		if e != nil {
			if p, ok := e.(*requestError); ok {
				return "", p.Status
			}
			t.Fatal(e)
		}
		return v.(result)["id"].(string), 200
	}
	choices := `["first","second"]`
	if _, code := write(Scope{s.Project, s.User, "agent"}, "", 0, true, choices); code != 403 {
		t.Fatal("agent")
	}
	if _, code := write(other, "", 0, true, choices); code != 400 {
		t.Fatal("foreign destination")
	}
	for _, bad := range []string{`["https://invalid.example"]`, `["first","first"]`, `[]`} {
		if _, code := write(s, "", 0, true, bad); code != 400 {
			t.Fatal("unexpected target", bad)
		}
	}
	id, code := write(s, "", 0, true, choices)
	if code != 200 {
		t.Fatal(code)
	}
	if _, code = write(other, id, 1, true, `["website"]`); code != 404 {
		t.Fatal("foreign link")
	}
	mux := http.NewServeMux()
	svc.routes(mux)
	visit := func(method string, cookie *http.Cookie) *http.Response {
		r := httptest.NewRequest(method, "/r/"+id+"?target=https://invalid.example", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Result()
	}
	if visit("HEAD", nil).StatusCode != 204 {
		t.Fatal("preview")
	}
	first := visit("GET", nil)
	if first.StatusCode != 302 || first.Header.Get("Location") != "https://wa.me/111" || len(first.Cookies()) != 1 {
		t.Fatalf("first %v", first)
	}
	last := first.Cookies()[0]
	if visit("GET", last).Header.Get("Location") != "https://wa.me/111" {
		t.Fatal("return visit")
	}
	if visit("GET", nil).Header.Get("Location") != "https://wa.me/222" {
		t.Fatal("return advanced cursor")
	}
	var wg sync.WaitGroup
	counts := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); counts <- visit("GET", nil).Header.Get("Location") }()
	}
	wg.Wait()
	close(counts)
	n := 0
	for url := range counts {
		if url == "https://wa.me/111" {
			n++
		} else if url != "https://wa.me/222" {
			t.Fatal(url)
		}
	}
	if n != 4 {
		t.Fatal("rotation", n)
	}
	active = false
	if visit("GET", last).Header.Get("Location") != "https://wa.me/222" {
		t.Fatal("revoked")
	}
	if _, code = write(s, id, 1, false, choices); code != 200 {
		t.Fatal("cannot disable despite missing target", code)
	}
	if visit("GET", nil).StatusCode != 410 {
		t.Fatal("disabled link")
	}
	if _, code = write(s, id, 1, true, `["website"]`); code != 409 {
		t.Fatal("stale write")
	}
	if _, code = write(s, id, 2, true, `["website"]`); code != 200 {
		t.Fatal(code)
	}
	if !strings.HasPrefix(visit("GET", last).Header.Get("Location"), "/widget/") {
		t.Fatal("widget")
	}
	_, err := a.db.Exec("UPDATE projects SET widget_enabled=false WHERE id=$1", s.Project)
	chatMust(t, err)
	if visit("GET", last).StatusCode != 410 {
		t.Fatal("disabled website")
	}
	var clicks, versions int
	chatMust(t, a.db.QueryRow("SELECT SUM(clicks) FROM diversion_hits WHERE link_id=$1 AND country='CN'", id).Scan(&clicks))
	chatMust(t, a.db.QueryRow("SELECT COUNT(*) FROM diversion_revisions WHERE link_id=$1", id).Scan(&versions))
	if clicks != 13 || versions != 3 {
		t.Fatalf("clicks/versions %d/%d", clicks, versions)
	}
	for _, scope := range []Scope{s, other} {
		data, e := svc.list(httptest.NewRequest("GET", "/", nil), scope)
		chatMust(t, e)
		rows := data.(result)["links"].([]result)
		if scope == s && (len(rows) != 1 || rows[0]["clicks"].(int64) != 13) || scope == other && len(rows) != 0 {
			t.Fatal(data)
		}
	}
}
