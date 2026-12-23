package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountProviderHTTPBoundary(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	provider := &channelMock{}
	provider.event = WhatsAppEvent{Provider: "mock", Account: "line", Channel: "line", EventID: "line-1", ExternalID: "visitor", Body: "Help"}
	_, e := a.db.Exec("INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,status,secret_ref) VALUES($1,'a','line','mock','line','Channel','active','ref')", s.Project)
	chatMust(t, e)
	cookie := newID() + newID()
	_, e = a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '5 minutes')", sum(cookie), s.User)
	chatMust(t, e)
	handler := a.handler(nil)
	receive := func(ch, mime string, signed bool, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/providers/"+ch+"/events", strings.NewReader("{}"))
		r.Header.Set("Content-Type", mime)
		if signed {
			r.Header.Set("X-Test", "verified")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("callback %s got %d expected %d", ch, w.Code, want)
		}
	}
	receive("line", "application/json", true, 503)
	a.adapters.messaging = provider
	handler = a.handler(nil)
	receive("line", "text/plain", true, 415)
	receive("line", "application/json", false, 401)
	receive("whatsapp", "application/json", true, 400)
	receive("line", "application/json", true, 200)
	receive("line", "application/json", true, 200)
	var id string
	chatMust(t, a.db.QueryRow("SELECT id FROM wa_people WHERE project_id=$1 AND account_id='a'", s.Project).Scan(&id))
	for path, content := range map[string]string{"/whatsapp": `"total":0`, "/channel-bot/a/threads/" + id: "Help"} {
		r := httptest.NewRequest("GET", "/api/projects/"+s.Project+path, nil)
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: cookie})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || strings.Count(w.Body.String(), content) != 1 {
			t.Fatalf("channel scope mismatch %s (%d)", path, w.Code)
		}
	}
	req := waRequest("", `{"action":"tag","value":"test","items":[{"id":"`+id+`","version":1}]}`)
	out, e := (&waService{a, provider}).batch(req, s)
	chatMust(t, e)
	if len(out.(result)["done"].([]string)) != 0 {
		t.Fatal("WhatsApp action modified LINE customer")
	}
}
