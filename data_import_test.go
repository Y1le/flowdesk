package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestArchiveImport(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	srv := httptest.NewServer(a.handler(nil))
	defer srv.Close()
	admin := newAPITester(t, srv.URL)
	admin.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var me testIdentity
	admin.request("GET", "/api/me", nil, &me, 200)
	path := "/api/projects/" + me.Projects[0].ID + "/archive-imports"
	other := "/api/projects/" + me.Projects[1].ID + "/archive-imports"
	c := `{"id":"A","name":"Sample","tags":["demo"],"messages":[{"id":"m","direction":"in","body":"hello","at":"2025-01-01T01:00:00Z","media":"https://media.example.invalid/file"}]}`
	malformed := strings.Replace(c, "https://media.example.invalid/file", "http://example.invalid", 1)
	lines := []string{c, c, "not JSON", malformed}
	body := result{"source": "salesmartly", "workspace": "s", "client_id": "batch-test-000001", "part": 1, "chunks": 2, "lines": lines}
	var data struct {
		ID                          string
		Saved, Rejected, Duplicates int
	}
	admin.request("POST", path+"/preview", body, &data, 200)
	if data.Saved != 1 || data.Duplicates != 1 || data.Rejected != 2 || data.ID != "" {
		t.Fatal(data)
	}
	var count int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM archive_imports").Scan(&count))
	if count != 0 {
		t.Fatal("preview persisted data")
	}
	admin.request("POST", path, body, nil, 400)
	body["confirm"] = true
	body["part"] = 2
	admin.request("POST", path, body, nil, 409)
	body["part"] = 1
	admin.request("POST", path, body, &data, 200)
	id := data.ID
	if data.Saved != 1 || id == "" {
		t.Fatal(data)
	}
	admin.request("POST", path, body, &data, 200)
	if data.ID != id || data.Saved != 1 {
		t.Fatal("retry changed counts")
	}
	body["lines"] = []string{strings.Replace(c, "Sample", "Modified", 1), strings.Replace(c, "A", "B", 1)}
	admin.request("POST", path, body, nil, 409)
	body["part"] = 2
	admin.request("POST", path, body, &data, 200)
	if data.Saved != 1 || data.Rejected != 1 {
		t.Fatal(data)
	}
	admin.request("GET", other+"/"+id, nil, nil, 404)
	admin.request("DELETE", other+"/"+id, nil, nil, 404)
	var detail struct {
		Customers []result
		Reports   []result
	}
	admin.request("GET", path+"/"+id, nil, &detail, 200)
	if len(detail.Customers) != 2 || len(detail.Reports) != 2 {
		t.Fatal("missing historical rows", detail)
	}
	var jobs []struct{ Saved, Messages, Media, Accepted int }
	admin.request("GET", path, nil, &jobs, 200)
	if len(jobs) != 1 || jobs[0].Saved != 2 || jobs[0].Messages != 2 || jobs[0].Media != 2 || jobs[0].Accepted != 2 {
		t.Fatal(jobs)
	}
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM chat_conversations").Scan(&count))
	if count != 0 {
		t.Fatal("historic data triggered active chat")
	}
	for _, source := range []string{"salesmartly", "yingdiantong", "chatwoot"} {
		payload := result{"source": source, "workspace": "s", "client_id": newID(), "confirm": true, "part": 1, "chunks": 1, "lines": []string{c}}
		admin.request("POST", path, payload, &data, 200)
		if (source == "salesmartly") != (data.Duplicates == 1) {
			t.Fatal(source, data)
		}
	}
	admin.request("DELETE", path+"/"+id, nil, nil, 200)
	admin.request("DELETE", path+"/"+id, nil, nil, 200)
	admin.request("POST", path, body, nil, 409)
	admin.request("GET", path+"/"+id, nil, &detail, 200)
	if len(detail.Customers) > 0 {
		t.Fatal("rollback left PII")
	}
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM archive_customers").Scan(&count))
	if count != 2 {
		t.Fatal("rollback affected unrelated source")
	}
	agent := newAPITester(t, srv.URL)
	agent.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var invite struct{ Token string }
	admin.request("POST", "/api/projects/"+me.Projects[0].ID+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", path, nil, nil, 403)
	agent.request("POST", path+"/preview", body, nil, 403)
	agent.request("DELETE", path+"/"+id, nil, nil, 403)
}
