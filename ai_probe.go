package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var aiRequestID = regexp.MustCompile("^[a-f0-9]{32}$")

func (svc *aiService) test(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var in struct {
		Request string `json:"request_id"`
		Quote   string `json:"quote"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !aiRequestID.MatchString(in.Request) {
		return nil, problem(400, "Invalid request ID")
	}
	ctx := r.Context()
	model, err := svc.selectModel(ctx, s)
	if err != nil {
		return nil, err
	}
	svc = model.service
	quote := svc.quote(s.Project, model)
	if quote == "" {
		return nil, problem(503, "AI test rate unavailable")
	}
	if quote != in.Quote {
		return nil, problem(409, "AI settings or price changed")
	}

	var status string
	err = svc.db.QueryRowContext(ctx, `INSERT INTO ai_probes(project_id,request_id,user_id,version,mode,model,status,provider)
 SELECT a.project_id,$2,m.user_id,a.version,a.mode,a.model,'running',a.provider
 FROM ai_settings a JOIN members m ON m.project_id=a.project_id
 WHERE a.project_id=$1 AND m.user_id=$3 AND a.version=$4 AND m.role='owner'
 ON CONFLICT DO NOTHING RETURNING status`, s.Project, in.Request, s.User, model.version).Scan(&status)
	if err == sql.ErrNoRows {
		err = svc.db.QueryRowContext(ctx, `SELECT status FROM ai_probes
   WHERE project_id=$1 AND request_id=$2 AND user_id=$3 AND version=$4`, s.Project, in.Request, s.User, model.version).Scan(&status)
		if err == sql.ErrNoRows {
			return nil, problem(409, "AI settings or request changed")
		}
		if err != nil {
			return nil, err
		}
		return result{"status": status, "request_id": in.Request}, nil
	}
	if err != nil {
		return nil, err
	}

	ref := "ai-test-" + in.Request
	if model.mode == "platform" {
		fresh, reserveErr := svc.reserveCredits(ctx, s, ref, "ai.test", svc.rate, svc.testCredits)
		if reserveErr != nil || !fresh {
			if err := svc.finish(ctx, s.Project, in.Request, "blocked"); err != nil {
				return nil, err
			}
			if reserveErr != nil {
				return nil, reserveErr
			}
			return nil, problem(409, "AI test already reserved")
		}
	}
	status = svc.probe(ctx, model)
	if model.mode == "platform" && status != "unknown" {
		amount := svc.testCredits
		if status == "rejected" {
			amount = 0
		}
		settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		err = svc.settleCredits(settle, s.Project, ref, amount)
		cancel()
		if err != nil {
			status = "unknown"
		}
	}
	if err = svc.finish(ctx, s.Project, in.Request, status); err != nil {
		return nil, err
	}
	return result{"status": status, "request_id": in.Request}, nil
}

func (svc *aiService) finish(ctx context.Context, project, request, status string) error {
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	_, err := svc.db.ExecContext(final, "UPDATE ai_probes SET status=$3 WHERE project_id=$1 AND request_id=$2", project, request, status)
	return err
}

func (svc *aiService) probe(ctx context.Context, model aiModel) string {
	data := result{"model": model.name, "messages": []result{{"role": "user", "content": "Reply with OK."}}}
	switch svc.provider {
	case "openai":
		data["max_completion_tokens"] = 128
	case "deepseek":
		data["thinking"] = result{"type": "disabled"}
		data["max_tokens"] = 16
	default:
		data["max_tokens"] = 8
	}
	payload, _ := json.Marshal(data)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, svc.endpoint, bytes.NewReader(payload))
	if err != nil {
		return "rejected"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+model.credential)
	resp, err := svc.client.Do(req)
	if err != nil {
		return "unknown"
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 400, 401, 403, 404, 422, 429:
		return "rejected"
	case 200:
		var data struct {
			Choices []struct{ Message struct{ Content string } }
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
		if err == nil && len(raw) <= 65536 && json.Unmarshal(raw, &data) == nil && len(data.Choices) > 0 && strings.TrimSpace(data.Choices[0].Message.Content) != "" {
			return "success"
		}
	}
	return "unknown"
}
