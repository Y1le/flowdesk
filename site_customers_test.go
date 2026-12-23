package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestCustomerListPluginScope(t *testing.T) {
	f := setupPluginTest(t)
	a := f.create("Sales", websiteBinding{f.one, true})
	b := f.create("Partners", websiteBinding{f.two, true})
	url := f.prefix + "/customers"
	f.session(a)
	for _, p := range []pluginSnapshot{a, b} {
		f.call(f.session(p), "POST", "/api/widget/"+p.Key+"/messages", result{"body": p.Name + " query", "client_id": "hello"}, nil, 200)
	}
	type directory struct {
		Total   int
		Items   []map[string]any
		Options struct{ Accounts []map[string]any }
	}
	var list directory
	data := f.call(f.one, "GET", url, nil, &list, 200)
	if list.Total != 1 || len(list.Options.Accounts) != 1 || strings.Contains(data, "Partners") || list.Items[0]["account"] != "Sales" {
		t.Fatal(data)
	}
	thread := f.chats(f.one, a)[0]
	key := "site:" + a.ID + ":" + thread.ID
	if list.Items[0]["conversation_id"] != thread.ID || list.Items[0]["key"] != key || list.Items[0]["reply_at"] == nil || list.Items[0]["last_at"] == nil {
		t.Fatal(data)
	}
	f.call(f.owner, "GET", url+"?channel=website", nil, &list, 200)
	if list.Total != 2 || len(list.Options.Accounts) != 3 {
		t.Fatal(list)
	}
	f.call(f.owner, "GET", url+"?account=site:"+b.ID+"&q=Partners", nil, &list, 200)
	if list.Total != 1 || list.Items[0]["account"] != "Partners" {
		t.Fatal(list)
	}
	f.call(f.one, "GET", url+"?account=site:"+b.ID, nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("other plugin exposed")
	}
	f.call(f.outsider, "GET", url, nil, nil, 403)
	f.call(f.one, "POST", url+"/export", result{}, nil, 403)
	f.call(f.owner, "POST", url+"/export", result{"keys": []string{key}}, &list, 200)
	if list.Total != 1 || list.Items[0]["key"] != key {
		t.Fatal(list)
	}
	change := result{"action": "delete", "keys": []string{key}}
	f.call(f.one, "POST", url+"/batch", change, nil, 403)
	f.call(f.owner, "POST", url+"/batch", result{"action": "delete", "keys": []string{key, "site:" + b.ID + ":" + thread.ID}}, nil, 409)
	f.call(f.owner, "POST", url+"/batch", change, nil, 200)
	f.call(f.one, "GET", url, nil, &list, 200)
	if list.Total != 0 || len(f.chats(f.one, a)) != 1 {
		t.Fatal("delete changed history or retained directory row")
	}
	f.call(f.owner, "GET", url+"?deleted=1", nil, &list, 200)
	if list.Total != 1 || list.Items[0]["key"] != key {
		t.Fatal(list)
	}
	change["action"] = "restore"
	f.call(f.owner, "POST", url+"/batch", change, nil, 200)
	f.call(f.one, "GET", url, nil, &list, 200)
	if list.Total != 1 {
		t.Fatal(list)
	}
	f.call(f.owner, "DELETE", fmt.Sprintf("%s/%s?version=%d", f.root, a.ID, a.Version), nil, nil, 200)
	f.call(f.one, "GET", url, nil, nil, 403)
	f.call(f.owner, "GET", url+"?account=site:"+a.ID, nil, &list, 200)
	if list.Total != 1 || list.Items[0]["plugin_deleted"] != true {
		t.Fatal("missing owner history", list)
	}
}
