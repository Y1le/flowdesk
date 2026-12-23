package main

import (
	"context"
	"testing"
)

type sampleReplyImport struct {
	project string
	count   int
	invalid bool
}

func (p *sampleReplyImport) Authorized(_ context.Context, project string) bool {
	return project == p.project
}
func (p *sampleReplyImport) Preview(_ context.Context, project, library, text string) ([]ReplyCandidate, error) {
	p.count++
	if p.invalid || project != p.project || library != "default" || text != "returns" {
		return []ReplyCandidate{{}}, nil
	}
	return []ReplyCandidate{{"Returns", "Within seven days", "FAQ"}}, nil
}
func TestReplyImportProvider(t *testing.T) {
	a, owner, agent, project, other := replyClients(t)
	adapter := &sampleReplyImport{project: project}
	a.adapters.replyImport = adapter
	path := "/api/projects/" + project + "/replies/libraries/default/"
	in := result{"text": "returns", "consent": true}
	agent.request("POST", path+"ai-import", in, nil, 403)
	owner.request("POST", "/api/projects/"+other+"/replies/libraries/default/ai-import", in, nil, 503)
	owner.request("POST", path+"ai-import", result{"text": "returns"}, nil, 400)
	if adapter.count != 0 {
		t.Fatal("unauthorized call")
	}
	var out struct{ Items []ReplyCandidate }
	owner.request("POST", path+"ai-import", in, &out, 200)
	if len(out.Items) != 1 || out.Items[0].Title != "Returns" {
		t.Fatal(out)
	}
	adapter.invalid = true
	owner.request("POST", path+"ai-import", in, nil, 502)
	var total int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM canned_replies WHERE project_id=$1", project).Scan(&total))
	if total != 0 {
		t.Fatal("preview saved without confirmation")
	}
	agent.request("POST", path+"reviewed", out, nil, 403)
	owner.request("POST", path+"reviewed", out, nil, 200)
	owner.request("POST", path+"reviewed", out, nil, 409)
}
