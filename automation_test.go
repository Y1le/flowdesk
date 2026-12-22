package main

import (
	"fmt"
	"net/http"
	"testing"
)

func TestWebsiteAutomation(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	key, token := testChatVisitor(t, a, s)
	add := func(actor Scope, action, value string) string {
		t.Helper()
		body := fmt.Sprintf(`{"name":"Pricing","request_id":%q,"keyword":"Price","action":%q,"value":%q}`, newID(), action, value)
		var id string
		for i := 0; i < 2; i++ {
			data, err := a.automationCreate(chatReq("", "", "", body), actor)
			chatMust(t, err)
			id2 := data.(map[string]string)["id"]
			if i == 1 && id != id2 {
				t.Fatal("duplicate created another rule")
			}
			id = id2
		}
		return id
	}
	send := func(id string) {
		t.Helper()
		body := fmt.Sprintf(`{"body":"PRICE?","client_id":%q}`, id)
		_, err := a.widgetPost(chatReq("", key, token, body))
		chatMust(t, err)
	}
	toggle := func(id string, actor Scope, enable bool) error {
		t.Helper()
		req := chatReq(id, "", "", fmt.Sprintf(`{"enabled":%t}`, enable))
		req.Method = http.MethodPatch
		_, err := a.automationChange(req, actor)
		return err
	}
	note := add(s, "note", "internal price follow-up")
	tag := add(s, "tag", "VIP")
	first := add(s, "reply", "first reply")
	second := add(s, "reply", "second reply")
	external := add(other, "reply", "wrong project")
	chatStatus(t, toggle(external, s, true), 404)
	chatMust(t, toggle(external, other, true))
	send("1")
	c := testChatRows(t, a, s)[0]
	if c.LastMessage != "PRICE?" || len(c.Tags) != 0 {
		t.Fatal("a disabled rule ran")
	}
	for _, id := range []string{note, tag, first, second} {
		chatMust(t, toggle(id, s, true))
	}
	send("2")
	send("2")
	c = testChatRows(t, a, s)[0]
	if c.Status != "unassigned" || c.Unread != 2 || !c.Waiting || len(c.Tags) != 1 || c.Tags[0] != "VIP" || c.LastMessage != "first reply" {
		t.Fatalf("unexpected state %+v", c)
	}
	var replyNull bool
	chatMust(t, a.db.QueryRow("SELECT first_reply_at IS NULL FROM chat_sessions WHERE project_id=$1", s.Project).Scan(&replyNull))
	if !replyNull {
		t.Fatal("automatic reply counted as human")
	}
	data, err := a.widgetHistory(chatReq("", key, token, ""))
	chatMust(t, err)
	messages := data.([]chatMessage)
	if len(messages) != 3 || messages[2].Body != "first reply" {
		t.Fatal("unexpected public messages")
	}
	data, err = a.staffHistory(chatReq(c.ID, "", "", ""), s)
	chatMust(t, err)
	messages = data.([]chatMessage)
	if len(messages) != 4 || messages[2].Kind != "note" || messages[2].Body != "internal price follow-up" {
		t.Fatalf("expected one private note: %+v", messages)
	}
	data, err = a.automationList(chatReq("", "", "", ""), s)
	chatMust(t, err)
	rules := data.([]websiteRule)
	if len(rules) != 4 || rules[0].Runs != 1 || rules[1].Runs != 1 || rules[2].Runs != 1 || rules[3].Skipped != 1 {
		t.Fatalf("bad counters: %+v", rules)
	}
	chatMust(t, toggle(first, s, false))
	send("3")
	c = testChatRows(t, a, s)[0]
	if c.LastMessage != "second reply" || len(c.Tags) != 1 {
		t.Fatal("disabled rule ran or duplicate tag appended")
	}
	req := chatReq(second, "", "", "")
	req.Method = http.MethodDelete
	_, err = a.automationChange(req, s)
	chatMust(t, err)
	send("4")
	if testChatRows(t, a, s)[0].LastMessage != "PRICE?" {
		t.Fatal("deleted rule ran")
	}
	chatStatus(t, toggle(second, s, true), 404)

	// Simulate a role downgrade after HTTP authentication but before saving.
	_, err = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	chatMust(t, err)
	chatStatus(t, toggle(note, s, false), 403)
	s.Role = "agent"
	_, err = a.automationList(req, s)
	chatStatus(t, err, 403)
}
