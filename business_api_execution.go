package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type BusinessAPIRequest struct {
	ToolID    string         `json:"-"`
	RequestID string         `json:"request_id"`
	Version   int            `json:"version"`
	Arguments map[string]any `json:"arguments"`
}

type BusinessAPIResult struct {
	RequestID string          `json:"request_id"`
	Status    string          `json:"status"`
	Reason    string          `json:"reason,omitempty"`
	Replay    bool            `json:"replay"`
	Data      json.RawMessage `json:"data,omitempty"`
}

type BusinessAPIGrant struct {
	Project, User, ToolID, RequestID, Destination, Access string
	Endpoint                                              string
	Authorized                                            bool
	Version                                               int
}

type BusinessAPIReply struct {
	Status string
	Data   json.RawMessage
}

// BusinessAPIAdapter resolves authorization from the project and the registered
// destination. Execute must honor the context and forward the request ID.
type BusinessAPIAdapter interface {
	Authorize(context.Context, BusinessAPIGrant) error
	Execute(context.Context, BusinessAPIGrant, map[string]any) (BusinessAPIReply, error)
}

type businessMock struct{}

func (businessMock) Authorize(_ context.Context, g BusinessAPIGrant) error {
	if g.Project != "" && g.User != "" && (g.Destination == "mock.lookup" && g.Access == "read" || g.Destination == "mock.write" && g.Access == "write") {
		return nil
	}
	return errors.New("mock authorization denied")
}

func (businessMock) Execute(_ context.Context, g BusinessAPIGrant, args map[string]any) (BusinessAPIReply, error) {
	data, err := json.Marshal(result{"simulated": true, "operation": g.Access, "accepted_fields": len(args), "reference": g.RequestID})
	return BusinessAPIReply{"succeeded", data}, err
}

type businessAction int

const (
	businessExecute businessAction = iota
	businessApprove
	businessLiveTest
)

func (svc *businessAPIService) approve(r *http.Request, s Scope) (any, error) {
	var in struct {
		BusinessAPIRequest
		Confirmed bool `json:"confirmed"`
	}
	if err := decodeBusiness(r, &in); err != nil {
		return nil, err
	}
	if !in.Confirmed {
		return nil, problem(400, "Confirm this write")
	}
	in.ToolID = r.PathValue("tool")
	return svc.reserve(r.Context(), s, in.BusinessAPIRequest, businessApprove)
}

func (svc *businessAPIService) testTool(r *http.Request, s Scope) (any, error) {
	var in struct {
		BusinessAPIRequest
		LiveConfirmed bool `json:"live_confirmed"`
	}
	if err := decodeBusiness(r, &in); err != nil {
		return nil, err
	}
	in.ToolID = r.PathValue("tool")
	mode := businessExecute
	if in.LiveConfirmed {
		mode = businessLiveTest
	}
	return svc.reserve(r.Context(), s, in.BusinessAPIRequest, mode)
}

// ExecuteBusinessAPI rechecks the current owner and tool version. A write must
// have an unexpired approval for this exact owner, request ID and argument set.
func (a *App) ExecuteBusinessAPI(ctx context.Context, s Scope, in BusinessAPIRequest) (BusinessAPIResult, error) {
	return newBusinessAPI(a).reserve(ctx, s, in, businessExecute)
}

func validBusinessArguments(params []businessParameter, args map[string]any) bool {
	remaining := len(args)
	for _, p := range params {
		v, ok := args[p.Name]
		if !ok {
			if p.Required {
				return false
			}
			continue
		}
		remaining--
		switch p.Type {
		case "string":
			str, ok := v.(string)
			if !ok || strings.TrimSpace(str) == "" || strings.ContainsRune(str, 0) || utf8.RuneCountInString(str) > 2000 {
				return false
			}
		case "boolean":
			if _, ok := v.(bool); !ok {
				return false
			}
		case "integer":
			n, ok := v.(json.Number)
			if !ok {
				return false
			}
			i, err := n.Int64()
			if err != nil || i > 9007199254740991 || i < -9007199254740991 {
				return false
			}
		case "number":
			n, ok := v.(json.Number)
			if !ok {
				return false
			}
			f, err := n.Float64()
			if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
				return false
			}
		default:
			return false
		}
	}
	return remaining == 0
}

func (svc *businessAPIService) reserve(ctx context.Context, s Scope, in BusinessAPIRequest, mode businessAction) (BusinessAPIResult, error) {
	approve := mode == businessApprove
	out := BusinessAPIResult{RequestID: in.RequestID}
	if !aiRequestID.MatchString(in.RequestID) || !aiRequestID.MatchString(in.ToolID) || in.Version < 1 || in.Arguments == nil {
		return out, problem(400, "Invalid request or version")
	}
	// Normalize Go callers and HTTP callers identically, without rounding an integer.
	raw, err := json.Marshal(in.Arguments)
	if err != nil || len(raw) > 65536 {
		return out, problem(400, "Invalid arguments")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var args map[string]any
	if decoder.Decode(&args) != nil {
		return out, problem(400, "Invalid arguments")
	}
	encoded, _ := json.Marshal([]any{s.Project, s.User, in.ToolID, in.Version, args})
	fingerprint := sum(string(encoded))
	grant := BusinessAPIGrant{Project: s.Project, User: s.User, ToolID: in.ToolID, Version: in.Version, RequestID: in.RequestID}
	var timeout int
	var adapter BusinessAPIAdapter
	err = svc.ownerTx(ctx, s, func(tx *sql.Tx) error {
		if _, err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,47))", s.Project+":"+in.RequestID); err != nil {
			return err
		}
		var previous string
		err := tx.QueryRow(`SELECT status,reason,fingerprint FROM business_api_history WHERE project_id=$1 AND request_id=$2`,
			s.Project, in.RequestID).Scan(&out.Status, &out.Reason, &previous)
		exists := err == nil
		if exists {
			if previous != fingerprint {
				return problem(409, "Request ID reused")
			}
			if out.Status == "expired" || out.Status == "revoked" {
				return problem(409, "Approval expired or revoked")
			}
		} else if err != sql.ErrNoRows {
			return err
		}

		var params []businessParameter
		var schema []byte
		err = tx.QueryRow(`SELECT destination,access,parameters,timeout_ms,endpoint,authorized FROM business_api_tools
            WHERE project_id=$1 AND id=$2 AND version=$3 AND enabled AND NOT deleted FOR SHARE`,
			s.Project, in.ToolID, in.Version).Scan(&grant.Destination, &grant.Access, &schema, &timeout, &grant.Endpoint, &grant.Authorized)
		if err != nil {
			return err
		}
		target, ok := svc.targets[grant.Destination]
		if !ok || target.adapter == nil || target.access != grant.Access {
			return problem(403, "Destination unavailable")
		}
		live := strings.HasPrefix(grant.Destination, "https.")
		if live && (!grant.Authorized || !publicEndpoint(grant.Endpoint)) {
			return problem(403, "Destination unavailable")
		}
		if !approve && live != (mode == businessLiveTest) {
			return problem(403, "Confirm the destination before testing")
		}
		if err = json.Unmarshal(schema, &params); err != nil {
			return err
		}
		if !validBusinessArguments(params, args) {
			return problem(400, "Invalid arguments")
		}
		if approve && grant.Access != "write" {
			return problem(400, "Read tools do not need approval")
		}
		if !approve && grant.Access == "write" && !exists {
			return problem(403, "Write approval required")
		}
		if exists && (approve || out.Status != "approved") {
			out.Replay = true
			return nil
		}

		action := "business_api.start"
		out.Status = "running"
		if approve {
			action = "business_api.approve"
			out.Status = "approved"
		}
		if exists {
			err = tx.QueryRow(`UPDATE business_api_runs SET status='running',started_at=clock_timestamp()
                WHERE project_id=$1 AND request_id=$2 AND status='approved' AND approved_at+interval '5 minutes'>clock_timestamp()
                RETURNING status`, s.Project, in.RequestID).Scan(&out.Status)
			if err == sql.ErrNoRows {
				return problem(409, "Approval expired or revoked")
			}
		} else {
			_, err = tx.Exec(`INSERT INTO business_api_runs(project_id,request_id,tool_id,version,actor,fingerprint,status,approved_at,started_at)
                VALUES($1,$2,$3,$4,$5,$6,$7,CASE WHEN $7='approved' THEN clock_timestamp() END,CASE WHEN $7='running' THEN clock_timestamp() END)`,
				s.Project, in.RequestID, in.ToolID, in.Version, s.User, fingerprint, out.Status)
		}
		if err != nil {
			return err
		}
		adapter = target.adapter
		return record(tx, s, action, in.RequestID)
	})
	if err != nil || out.Replay {
		return out, err
	}
	svc.changed(s.Project)
	if approve {
		return out, nil
	}

	out = callBusiness(ctx, adapter, grant, args, time.Duration(timeout)*time.Millisecond)
	// The caller may already have disconnected after dispatch.
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	tx, err := svc.db.BeginTx(finalCtx, nil)
	if err != nil {
		return BusinessAPIResult{}, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`UPDATE business_api_runs SET status=$3,reason=$4,finished_at=clock_timestamp()
        WHERE project_id=$1 AND request_id=$2 AND status='running' RETURNING status`,
		s.Project, in.RequestID, out.Status, out.Reason).Scan(&out.Status)
	if err != nil {
		return BusinessAPIResult{}, err
	}
	if err = record(tx, s, "business_api.finish", in.RequestID); err != nil {
		return BusinessAPIResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return BusinessAPIResult{}, err
	}
	svc.changed(s.Project)
	return out, nil
}

func callBusiness(parent context.Context, adapter BusinessAPIAdapter, g BusinessAPIGrant, args map[string]any, timeout time.Duration) BusinessAPIResult {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	done := make(chan BusinessAPIResult, 1)
	go func() {
		out := BusinessAPIResult{RequestID: g.RequestID, Status: "rejected", Reason: "authorization"}
		if err := adapter.Authorize(ctx, g); err != nil || ctx.Err() != nil {
			done <- out
			return
		}
		reply, err := adapter.Execute(ctx, g, args)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			out.Status, out.Reason = "unknown", "timeout"
		case err != nil:
			out.Status, out.Reason = "unknown", "uncertain"
		case reply.Status == "rejected":
			out.Reason = "declined"
		case reply.Status == "succeeded" && len(reply.Data) <= 16384 && (len(reply.Data) == 0 || json.Valid(reply.Data)):
			out.Status, out.Reason, out.Data = "succeeded", "", reply.Data
		default:
			out.Status, out.Reason = "unknown", "uncertain"
		}
		done <- out
	}()
	select {
	case out := <-done:
		if ctx.Err() == nil {
			return out
		}
	case <-ctx.Done():
	}
	reason := "cancelled"
	if ctx.Err() == context.DeadlineExceeded {
		reason = "timeout"
	}
	return BusinessAPIResult{RequestID: g.RequestID, Status: "unknown", Reason: reason}
}

type businessHTTPS struct {
	client *http.Client
}

func (b businessHTTPS) Authorize(_ context.Context, g BusinessAPIGrant) error {
	if !g.Authorized || !publicEndpoint(g.Endpoint) || g.Destination != "https."+g.Access || (g.Access != "read" && g.Access != "write") {
		return errors.New("HTTPS tool not authorized")
	}
	return nil
}

func (b businessHTTPS) Execute(ctx context.Context, g BusinessAPIGrant, args map[string]any) (BusinessAPIReply, error) {
	var req *http.Request
	var err error
	if g.Access == "read" {
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, g.Endpoint, nil)
		if err != nil {
			return BusinessAPIReply{}, err
		}
		q := req.URL.Query()
		for k, v := range args {
			q.Set(k, fmt.Sprint(v))
		}
		req.URL.RawQuery = q.Encode()
	} else {
		body, err := json.Marshal(args)
		if err != nil {
			return BusinessAPIReply{}, err
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, g.Endpoint, bytes.NewReader(body))
		if err != nil {
			return BusinessAPIReply{}, err
		}
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Idempotency-Key", g.RequestID)
	resp, err := b.client.Do(req)
	if err != nil {
		return BusinessAPIReply{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return BusinessAPIReply{Status: "succeeded"}, nil
	case resp.StatusCode == http.StatusRequestTimeout:
		return BusinessAPIReply{}, context.DeadlineExceeded
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return BusinessAPIReply{Status: "rejected"}, nil
	case resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.StatusCode == http.StatusAccepted:
		return BusinessAPIReply{}, errors.New("unconfirmed outcome")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if err != nil || len(data) == 0 || len(data) > 16384 || !utf8.Valid(data) || !json.Valid(data) {
		return BusinessAPIReply{}, errors.New("invalid receipt")
	}
	return BusinessAPIReply{"succeeded", data}, nil
}
