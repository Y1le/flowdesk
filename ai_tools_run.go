package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (svc *aiTools) runTool(r *http.Request, s Scope) (any, error) {
	var in toolInput
	if decode(r, &in) != nil || !aiRequestID.MatchString(in.Request) || toolInstructions[in.Tool] == "" || in.Version < 1 || !in.Automatic && !in.Confirmed {
		return nil, problem(400, "Confirm this tool request")
	}
	id := r.PathValue("id")
	if in.Automatic {
		if in.Tool != "candidates" || in.Latest == "" || in.Draft != "" || len(in.Media) > 0 {
			return nil, problem(400, "Invalid automatic request")
		}
		in.Request = toolHash("auto", s.Project, id, in.Latest)[:32]
	}
	ref := "ai-tool-" + in.Request
	fingerprint := toolHash(id, in)
	ctx := r.Context()
	var d toolSettings
	var chat toolContext
	var p toolPrompt
	var replay result
	err := svc.withCreditLock(ctx, s.Project, func(c *creditTx) error {
		var err error
		d, err = svc.loadTools(c.Tx, s, false)
		if err != nil {
			return err
		}
		chat, err = d.context(c.Tx, s, id)
		if err != nil {
			return err
		}
		if !d.Effective || in.Version != d.Version || chat.latest != in.Latest {
			return problem(409, "Tool settings or conversation changed")
		}
		if !slices.Contains(d.available(s, chat), in.Tool) || in.Automatic && !d.automatic(s, chat) {
			return problem(403, "Tool access denied")
		}
		var status, hash, user string
		err = c.QueryRow(`SELECT CASE WHEN status='running' AND created_at<clock_timestamp()-interval '5 minutes' THEN 'unknown' ELSE status END,
  fingerprint,user_id FROM ai_tool_runs WHERE project_id=$1 AND request_id=$2`, s.Project, in.Request).Scan(&status, &hash, &user)
		if err == nil {
			if hash != fingerprint || user != s.User {
				return problem(409, "Request ID already used")
			}
			replay = result{"request_id": in.Request, "replayed": true, "status": status}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if d.Calls >= d.Policy.CallLimit || d.Policy.Cap-d.Spent-d.Frozen < d.Price {
			return problem(409, "AI tools budget reached")
		}
		if c.Balance < d.Price {
			return problem(409, "Insufficient project credits")
		}
		p, err = d.prepareTool(c.Tx, s, chat, in)
		if err != nil {
			return err
		}
		_, err = c.Exec(`INSERT INTO ai_tool_runs(project_id,request_id,fingerprint,conversation_id,session_id,user_id,settings_version,
 tool,automatic,provider,model,mode,rate,credits,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'running')`,
			s.Project, in.Request, fingerprint, id, chat.session, s.User, d.Version, in.Tool, in.Automatic, d.Provider, d.Model, d.Mode, d.Rate, d.Price)
		if err != nil {
			return err
		}
		if d.Price > 0 {
			if _, err = c.Exec(`INSERT INTO credit_holds(project_id,ref,user_id,feature,rate_version,reserved) VALUES($1,$2,$3,$4,$5,$6)`, s.Project, ref, s.User, "ai.tools."+in.Tool, d.Rate, d.Price); err != nil {
				return err
			}
			if err = c.record(ctx, "hold", "", ref, -d.Price, d.Price); err != nil {
				return err
			}
		}
		if _, err = c.Exec("UPDATE ai_tool_settings SET frozen=frozen+$2,calls=calls+1 WHERE project_id=$1", s.Project, d.Price); err != nil {
			return err
		}
		return record(c.Tx, s, "ai.tools.run", in.Tool+" "+ref+" "+chat.session)
	})
	if err != nil || replay != nil {
		return replay, err
	}

	// A tool response is transient. A retry gets the status, never a second model call.
	status, raw := "rejected", ""
	if ctx.Err() == nil {
		if in.Tool == "image" || in.Tool == "voice" {
			status, raw = svc.media.Recognize(ctx, d.model, in.Tool, in.Media)
		} else {
			status, raw = p.generate(ctx)
		}
	}
	var answer result
	if status == "success" && !strings.Contains(raw, d.model.credential) {
		answer = d.toolOutput(p, in.Tool, raw)
	}
	if answer == nil && status != "rejected" {
		status = "unknown"
	}
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()
	charge := d.Price
	err = svc.withCreditLock(final, s.Project, func(c *creditTx) error {
		if status == "success" {
			latest, e := svc.loadTools(c.Tx, s, false)
			var now toolContext
			if e == nil {
				now, e = latest.context(c.Tx, s, id)
			}
			var denied *requestError
			if e != nil && !errors.As(e, &denied) {
				return e
			}
			if e != nil || !latest.Effective || latest.Version != d.Version || now != chat {
				status, answer = "superseded", nil
			}
		}
		if status != "unknown" && d.Price > 0 {
			if status == "rejected" {
				charge = 0
			}
			if e := c.settle(final, ref, charge); e != nil {
				return e
			}
			if _, e := c.Exec("UPDATE ai_tool_settings SET frozen=frozen-$2,spent=spent+$3 WHERE project_id=$1", s.Project, d.Price, charge); e != nil {
				return e
			}
		}
		_, e := c.Exec("UPDATE ai_tool_runs SET status=$3,credits=$4 WHERE project_id=$1 AND request_id=$2", s.Project, in.Request, status, charge)
		return e
	})
	if err != nil {
		return nil, err
	}
	return result{"request_id": in.Request, "status": status, "answer": answer, "credits": charge, "session": chat.session}, nil
}
