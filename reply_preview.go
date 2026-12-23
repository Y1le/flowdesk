package main

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

type ReplyCandidate struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Category string `json:"category"`
}

// Preview is available only for a project with an independently authorized
// provider. Paid model calls require a separate budget approval and settlement.
type ReplyImportProvider interface {
	Authorized(ctx context.Context, project string) bool
	Preview(ctx context.Context, project, library, text string) ([]ReplyCandidate, error)
}

func (a *App) previewReplies(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	id := r.PathValue("library")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	check := func() error {
		var allowed bool
		err := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM reply_libraries l
   JOIN members m ON m.project_id=l.project_id AND m.role='owner' AND m.user_id=$2
   WHERE l.project_id=$1 AND l.id=$3)`, s.Project, s.User, id).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return problem(404, "Reply library not found")
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	provider := a.adapters.replyImport
	if provider == nil || !provider.Authorized(ctx, s.Project) {
		return nil, problem(503, "AI reply import is not authorized")
	}
	var in struct {
		Text    string
		Consent bool
	}
	if decode(r, &in) != nil || !in.Consent || in.Text == "" || !chatText(in.Text, 16000) || materialSecret(in.Text) {
		return nil, problem(400, "Invalid reply import text or consent")
	}
	items, err := provider.Preview(ctx, s.Project, id, in.Text)
	if err != nil || len(items) == 0 || len(items) > 50 {
		return nil, problem(502, "Invalid reply candidates")
	}
	for i, item := range items {
		row := replyContent{LibraryID: id, Title: item.Title, Body: item.Body, Category: item.Category}
		if !row.valid() || materialSecret(item.Title+"\n"+item.Category+"\n"+item.Body) {
			return nil, problem(502, "Invalid reply candidates")
		}
		items[i] = ReplyCandidate{row.Title, row.Body, row.Category}
	}
	if err := check(); err != nil {
		return nil, err
	}
	if !provider.Authorized(ctx, s.Project) {
		return nil, problem(503, "AI reply import is not authorized")
	}
	return result{"items": items}, nil
}

func saveReviewedReplies(tx *sql.Tx, r *http.Request, s Scope, library replyLibrary) (any, error) {
	var in struct{ Items []ReplyCandidate }
	if decode(r, &in) != nil || len(in.Items) == 0 || len(in.Items) > 50 {
		return nil, problem(400, "Invalid reply selection")
	}
	for _, item := range in.Items {
		p := replyContent{LibraryID: library.ID, Title: item.Title, Body: item.Body, Category: item.Category}
		if !p.valid() || materialSecret(item.Title+"\n"+item.Category+"\n"+item.Body) {
			return nil, problem(400, "Invalid reply")
		}
		if _, err := insertReply(tx, s, p); err != nil {
			return nil, err
		}
	}
	return result{"count": len(in.Items)}, recordRequest(tx, r, s, "reply.import", library.ID)
}
