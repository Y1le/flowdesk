package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"
)

func (a *App) openWorker(ctx context.Context) {
	p := newOpenPlatform(a)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	last := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if now.Sub(last) > time.Minute {
				if _, err := a.db.ExecContext(ctx, "DELETE FROM open_requests WHERE received_at<now()-interval '11 minutes'"); err == nil {
					last = now
				}
			}
			if len(p.key) != 32 {
				continue
			}
			for range 25 {
				ok, e := p.deliver(ctx)
				if e != nil || !ok {
					break
				}
			}
		}
	}
}

func (p *openPlatform) deliver(ctx context.Context) (bool, error) {
	if len(p.key) != 32 {
		return false, nil
	}
	var app, group, dest, topic, subject, project string
	var id int64
	var version, attempt int
	var created time.Time
	err := p.db.QueryRowContext(ctx, `WITH next AS (
 SELECT id FROM open_deliveries WHERE state IN ('queued','retry','sending') AND due<=now() ORDER BY due,id LIMIT 1 FOR UPDATE SKIP LOCKED
 ) UPDATE open_deliveries d SET state='sending',attempts=attempts+1,due=now()+interval '1 minute'
 FROM next WHERE d.id=next.id RETURNING d.id,client_id,version,project_id,label,destination,event,subject,attempts,created_at`).Scan(&id, &app, &version, &project, &group, &dest, &topic, &subject, &attempt, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	finish := func(state string, status int) (bool, error) {
		_, e := p.db.ExecContext(ctx, `UPDATE open_deliveries SET state=$2,status=$3,due=now()+make_interval(secs=>$4)
   WHERE id=$1 AND attempts=$5 AND state='sending'`, id, state, status, float64(int(5)<<min(attempt, 8)), attempt)
		return true, e
	}
	if attempt > 5 {
		return finish("failed", 0)
	}
	var gen string
	err = p.db.QueryRowContext(ctx, `SELECT c.generation FROM open_clients c JOIN open_hooks h ON h.client_id=c.id
 WHERE c.id=$1 AND c.version=$2 AND c.enabled AND h.enabled AND h.destination=$3 AND h.label=$4
 AND c.project_id=$5 AND 'events'=ANY(c.scopes) AND (cardinality(h.events)=0 OR $6=ANY(h.events))`, app, version, dest, group, project, topic).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) || !slices.Contains(p.approved, dest) {
		return finish("cancelled", 0)
	}
	if err != nil {
		return false, err
	}
	payload, err := json.Marshal(result{"event_id": fmt.Sprint(id), "project": project, "group": group, "event": topic, "subject": subject, "occurred_at": created.UTC(), "version": version})
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", dest, bytes.NewReader(payload))
	if err != nil {
		return finish("failed", 0)
	}
	stamp := fmt.Sprint(time.Now().Unix())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-ID", app)
	req.Header.Set("X-Timestamp", stamp)
	req.Header.Set("X-Signature", openMAC([]byte(p.secret(app, gen, "notify")), stamp+"\n"+string(payload)))
	client := http.Client{Transport: p.transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	status := 0
	if e == nil {
		status = res.StatusCode
		res.Body.Close()
		if status >= 200 && status <= 299 {
			return finish("delivered", status)
		}
	}
	if attempt >= 5 || status >= 300 && status < 500 && status != 408 && status != 429 {
		return finish("failed", status)
	}
	return finish("retry", status)
}
