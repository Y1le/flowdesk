package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMaterialBatchAtomicity(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	srv := httptest.NewServer(a.handler(nil))
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	for _, u := range []apiTester{owner, agent} {
		u.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	p := "/api/projects/" + me.Projects[0].ID
	root := p + "/materials"
	var token struct{ Token string }
	owner.request("POST", p+"/invites", result{}, &token, 200)
	agent.request("POST", "/api/invites/accept", token, nil, 200)
	var items []result
	for _, name := range []string{"Returns", "Orders"} {
		var item struct{ ID string }
		owner.request("POST", root, result{"name": name, "filename": "demo.txt", "size": 5}, &item, 200)
		owner.request("PUT", root+"/"+item.ID+"/chunk", result{"offset": 0, "data": []byte("Hello")}, nil, 200)
		items = append(items, result{"id": item.ID, "version": 1, "text": name + " approved"})
	}
	batch := root + "/batch"
	publish := result{"action": "sync", "library": "Help", "items": items}
	agent.request("POST", batch, publish, nil, 403)
	owner.request("POST", "/api/projects/"+me.Projects[1].ID+"/materials/batch", publish, nil, 409)
	owner.request("POST", batch, result{"action": "sync", "library": "Help", "items": []result{items[0], items[0]}}, nil, 400)
	items[1]["version"] = 2
	owner.request("POST", batch, publish, nil, 409)
	var kb struct{ Total int }
	owner.request("GET", p+"/knowledge", nil, &kb, 200)
	if kb.Total != 0 {
		t.Fatal("partial publication")
	}
	items[1]["version"] = 1
	owner.request("POST", batch, publish, nil, 200)
	owner.request("POST", batch, publish, nil, 409)
	var count struct{ Total int }
	remove := result{"action": "delete", "items": items}
	items[0]["version"] = 2
	owner.request("POST", batch, remove, nil, 409)
	owner.request("GET", root, nil, &count, 200)
	if count.Total != 2 {
		t.Fatal("partial deletion")
	}
	items[1]["version"] = 2
	agent.request("POST", batch, remove, nil, 403)
	owner.request("POST", batch, remove, nil, 200)
	owner.request("GET", root, nil, &count, 200)
	owner.request("GET", p+"/knowledge", nil, &kb, 200)
	if count.Total != 0 || kb.Total != 2 {
		t.Fatal("batch deletion must retain approved documents", count, kb)
	}
}

func TestMaterialUploadAccessAndSync(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.knowledgeRoutes(m)
	a.materialRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	for _, u := range []apiTester{owner, agent} {
		u.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	p := "/api/projects/" + me.Projects[0].ID
	root := p + "/materials"
	other := "/api/projects/" + me.Projects[1].ID + "/materials"
	agent.request("GET", root, nil, nil, 403)
	var token struct{ Token string }
	owner.request("POST", p+"/invites", result{}, &token, 200)
	agent.request("POST", "/api/invites/accept", token, nil, 200)
	var item struct{ ID string }
	file := []byte("Original handout 说明")
	init := result{"filename": "安全说明.txt", "name": "手册", "size": len(file), "category": "指南", "description": "Published"}
	agent.request("POST", root, init, nil, 403)
	for _, name := range []string{"../../secret.txt", "one\r\nheader.txt", "vector.svg", ".env", "bad.exe", "private.key"} {
		owner.request("POST", root, result{"name": "test", "filename": name, "size": 4}, nil, 400)
	}
	owner.request("POST", root, result{"name": "test", "filename": "bad.txt", "size": 21 << 20}, nil, 400)
	owner.request("POST", root, init, &item, 200)
	entry := root + "/" + item.ID
	agent.request("GET", entry+"/download", nil, nil, 404)
	chunk := result{"offset": 0, "data": file}
	agent.request("PUT", entry+"/chunk", chunk, nil, 403)
	owner.request("PUT", other+"/"+item.ID+"/chunk", chunk, nil, 404)
	owner.request("PUT", entry+"/chunk", result{"offset": 4, "data": file}, nil, 409)
	owner.request("PUT", entry+"/chunk", chunk, nil, 200)
	owner.request("PUT", entry+"/chunk", chunk, nil, 200)
	owner.request("GET", other+"/"+item.ID+"/download", nil, nil, 404)
	res, err := agent.client.Get(srv.URL + entry + "/download")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || !bytes.Equal(b, file) || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment;") || res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatal("unsafe or altered download")
	}
	var listing json.RawMessage
	agent.request("GET", root+"?category=指南&kind=file&q=手册", nil, &listing, 200)
	if !strings.Contains(string(listing), item.ID) || strings.Contains(string(listing), "Original handout") {
		t.Fatal("incorrect list metadata")
	}
	agent.request("GET", root+"?uncategorized=true", nil, &listing, 200)
	if strings.Contains(string(listing), item.ID) {
		t.Fatal("unknown category filter")
	}
	edit := result{"version": 1, "name": "退货手册", "description": "approved", "category": "售后"}
	agent.request("PATCH", entry, edit, nil, 403)
	owner.request("PATCH", entry, edit, nil, 200)
	owner.request("PATCH", entry, edit, nil, 409)
	sync := result{"version": 2, "library": "业务", "text": "确认后的片段"}
	agent.request("POST", entry+"/sync", sync, nil, 403)
	var link struct{ ID string }
	owner.request("POST", entry+"/sync", sync, &link, 200)
	owner.request("POST", entry+"/sync", sync, nil, 409)
	var kb struct {
		Items []struct{ Body, Title, Library string }
		Total int
	}
	agent.request("GET", p+"/knowledge", nil, &kb, 200)
	if kb.Total != 1 || kb.Items[0].Title != "退货手册" || kb.Items[0].Body != "确认后的片段" || kb.Items[0].Library != "业务" {
		t.Fatal("wrong knowledge sync")
	}
	sync["version"], sync["text"] = 3, "修订片段"
	owner.request("POST", entry+"/sync", sync, nil, 200)
	agent.request("GET", p+"/knowledge", nil, &kb, 200)
	if kb.Total != 1 || kb.Items[0].Body != "修订片段" {
		t.Fatal("duplicate or stale knowledge sync")
	}
	owner.request("PUT", p+"/knowledge/"+link.ID, result{"version": 2, "library": "业务", "kind": "document", "title": "Edited independently", "body": "Manual", "enabled": true}, nil, 200)
	sync["version"] = 4
	owner.request("POST", entry+"/sync", sync, nil, 409)
	owner.request("DELETE", entry, result{"version": 1}, nil, 409)
	owner.request("DELETE", entry, result{"version": 4, "delete_knowledge": true}, nil, 409)
	owner.request("DELETE", entry, result{"version": 4}, nil, 200)
	owner.request("GET", entry+"/download", nil, nil, 404)
	agent.request("GET", p+"/knowledge", nil, &kb, 200)
	if kb.Total != 1 || kb.Items[0].Body != "Manual" {
		t.Fatal("overwrote independent knowledge edit")
	}
}

func TestMaterialQuotaAndConcurrentSync(t *testing.T) {
	a := testApp(t)
	project := testProject(t, a)
	open := func(size int) (any, error) {
		raw, _ := json.Marshal(result{"name": "book", "filename": "book.txt", "size": size})
		return a.createMaterial(httptest.NewRequest("POST", "/", bytes.NewReader(raw)), project)
	}
	for range 12 {
		if _, err := open(20 << 20); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := open(17 << 20); err == nil {
		t.Fatal("quota ignored for staged uploads")
	}
	if _, err := a.db.Exec("UPDATE materials SET updated_at=now()-interval '26 hours'"); err != nil {
		t.Fatal(err)
	}
	file, err := open(3)
	if err != nil {
		t.Fatal(err)
	}
	id := file.(result)["id"].(string)
	var count int
	if err = a.db.QueryRow("SELECT count(*) FROM materials").Scan(&count); err != nil || count != 1 {
		t.Fatal("expired uploads survived")
	}
	r := httptest.NewRequest("PUT", "/", strings.NewReader(`{"offset":0,"data":"YWJj"}`))
	r.SetPathValue("material", id)
	if _, err = a.materialChunk(r, project); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			r := httptest.NewRequest("POST", "/", strings.NewReader(`{"version":1,"library":"Public","text":"abc"}`))
			r.SetPathValue("material", id)
			if _, e := a.syncMaterial(r, project); e == nil {
				wins.Add(1)
			} else if p, ok := e.(*requestError); !ok || p.Status != 409 {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("concurrent sync created duplicate entries")
	}
	r = httptest.NewRequest("DELETE", "/", strings.NewReader(`{"version":2,"delete_knowledge":true}`))
	r.SetPathValue("material", id)
	if _, err = a.removeMaterial(r, project); err != nil {
		t.Fatal(err)
	}
	if err = a.db.QueryRow("SELECT count(*) FROM knowledge_entries").Scan(&count); err != nil || count != 0 {
		t.Fatal("linked knowledge not removed")
	}
}

func TestMaterialsChunkAndFormat(t *testing.T) {
	a := testApp(t)
	m := http.NewServeMux()
	a.sandbox = true
	a.identityRoutes(m)
	a.materialRoutes(m)
	server := httptest.NewServer(m)
	defer server.Close()
	client := newAPITester(t, server.URL)
	client.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var me testIdentity
	client.request("GET", "/api/me", nil, &me, 200)
	root := "/api/projects/" + me.Projects[0].ID + "/materials"
	start := func(name string, n int) string {
		var entry struct{ ID string }
		client.request("POST", root, result{"name": "file", "filename": name, "size": n}, &entry, 200)
		return root + "/" + entry.ID
	}
	block := bytes.Repeat([]byte("x"), 512<<10)
	path := start("book.txt", len(block)+1)
	client.request("PUT", path+"/chunk", result{"offset": 0, "data": block}, nil, 200)
	client.request("PUT", path+"/chunk", result{"offset": 0, "data": block}, nil, 200)
	client.request("GET", path+"/download", nil, nil, 404)
	client.request("PUT", path+"/chunk", result{"offset": len(block), "data": []byte("!")}, nil, 200)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	photo := start("real.png", buf.Len())
	client.request("PUT", photo+"/chunk", result{"offset": 0, "data": buf.Bytes()}, nil, 200)
	for _, name := range []string{"fake.png", "fake.jpg", "fake.mp4", "fake.pdf", "fake.txt"} {
		data := []byte("<html><script>alert(1)</script></html>")
		file := start(name, len(data))
		client.request("PUT", file+"/chunk", result{"offset": 0, "data": data}, nil, 415)
		client.request("GET", file+"/download", nil, nil, 404)
		client.request("DELETE", file, result{"version": 0}, nil, 200)
	}
}
