package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouterWithFrontend(t *testing.T) {
	a := &App{}
	h := a.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, test := range []struct {
		method, path string
		status       int
	}{{"GET", "/chat", 204}, {"GET", "/api/missing", 404}, {"POST", "/chat", 405}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		if w.Code != test.status {
			t.Errorf("%s %s got %d", test.method, test.path, w.Code)
		}
	}
}
