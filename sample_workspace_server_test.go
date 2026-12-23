package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func sampleControlPath(t *testing.T, key string) string {
	t.Helper()
	path := os.Getenv(key)
	root, err := os.Getwd()
	chatMust(t, err)
	if !filepath.IsAbs(path) {
		t.Fatalf("%s must be an absolute path", key)
	}
	if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
		t.Fatalf("%s must be outside the repository", key)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s must be a new file", key)
	}
	return path
}

func TestSampleWorkspaceServer(t *testing.T) {
	if os.Getenv("TEST_WORKSPACE_READY") == "" {
		return
	}
	ready := sampleControlPath(t, "TEST_WORKSPACE_READY")
	stop := sampleControlPath(t, "TEST_WORKSPACE_STOP")
	if strings.EqualFold(filepath.Clean(ready), filepath.Clean(stop)) {
		t.Fatal("Use distinct ready and stop files")
	}
	web := os.Getenv("TEST_WORKSPACE_WEB")
	if web == "" {
		web = "web/dist"
	}
	_, err := os.Stat(filepath.Join(web, "index.html"))
	chatMust(t, err)

	opts, err := redis.ParseURL(os.Getenv("TEST_REDIS_URL"))
	if err != nil {
		t.Fatal("Set TEST_REDIS_URL to a local test Redis instance")
	}
	host, _, err := net.SplitHostPort(opts.Addr)
	if err != nil || (host != "localhost" && !net.ParseIP(host).IsLoopback()) {
		t.Fatal("TEST_REDIS_URL must point to loopback")
	}
	f := newSampleWorkspace(t)
	f.cache = redis.NewClient(opts)
	defer f.cache.Close()
	chatMust(t, f.cache.Ping(t.Context()).Err())

	s := httptest.NewUnstartedServer(nil)
	addr := s.Listener.Addr().String()
	if !s.Listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		t.Fatal("Non-loopback listener")
	}
	serve := f.handler(webHandler(web))
	// The hostedTestProvider keeps the latest grant per channel.
	var accountMu sync.Mutex
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr || strings.HasPrefix(r.URL.Path, "/r/") {
			http.Error(w, "Local workspace only", http.StatusForbidden)
			return
		}
		if strings.Contains(r.URL.Path, "/hosted-accounts/") || strings.Contains(r.URL.Path, "/proxies") {
			accountMu.Lock()
			defer accountMu.Unlock()
		}
		r.Header.Del("Cookie")
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: f.cookie})
		serve.ServeHTTP(w, r)
	})
	s.Start()
	defer s.Close()
	defer s.CloseClientConnections()
	chatMust(t, os.WriteFile(ready, []byte(s.URL), 0600))
	defer os.Remove(ready)
	t.Log(s.URL)
	end := time.Now().Add(45 * time.Minute)
	if d, ok := t.Deadline(); ok && d.Before(end) {
		end = d.Add(-15 * time.Second)
	}
	for time.Now().Before(end) {
		if _, err := os.Stat(stop); err == nil {
			return
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
