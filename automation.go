package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (a *App) automationRoutes(m *http.ServeMux) {
	const p = "/api/projects/{project}/automation"
	a.project(m, "GET "+p, a.automationList)
	a.project(m, "POST "+p, a.automationCreate)
	a.project(m, "PATCH "+p+"/{id}", a.automationChange)
	a.project(m, "DELETE "+p+"/{id}", a.automationChange)
	const plugin = "/api/projects/{project}/site-plugins/{plugin}/automation"
	a.project(m, "GET "+plugin, a.pluginRuleList)
	a.project(m, "PATCH "+plugin+"/{id}", a.automationChange)
}

type websiteRule struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Keyword   string    `json:"keyword"`
	Action    string    `json:"action"`
	Value     string    `json:"value"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	Runs      int64     `json:"runs"`
	Skipped   int64     `json:"skipped"`
}

func (a *App) automationList(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	return readWebsiteRules(a.db.QueryContext(r.Context(), `SELECT r.id,r.name,r.keyword,r.action,r.value,r.enabled,r.created_at,
        count(e.rule_id) FILTER(WHERE e.outcome='applied'), count(e.rule_id) FILTER(WHERE e.outcome<>'applied')
        FROM automation_rules r
        LEFT JOIN automation_runs e ON e.project_id=r.project_id AND e.rule_id=r.id AND e.created_at>=now()-interval '7 days'
        WHERE r.project_id=$1 AND r.deleted_at IS NULL AND EXISTS (
            SELECT FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner')
        GROUP BY r.project_id,r.id ORDER BY r.created_at,r.id`, s.Project, s.User))
}

func readWebsiteRules(rows *sql.Rows, err error) ([]websiteRule, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []websiteRule{}
	for rows.Next() {
		var rule websiteRule
		if err = rows.Scan(&rule.ID, &rule.Name, &rule.Keyword, &rule.Action, &rule.Value, &rule.Enabled, &rule.CreatedAt, &rule.Runs, &rule.Skipped); err != nil {
			return nil, err
		}
		list = append(list, rule)
	}
	return list, rows.Err()
}

func (a *App) editAutomation(r *http.Request, s Scope, action string, edit func(*sql.Tx) (string, bool, error)) (any, error) {
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var role string
	err = tx.QueryRow(`SELECT m.role FROM projects p JOIN members m ON m.project_id=p.id
        WHERE p.id=$1 AND m.user_id=$2 FOR KEY SHARE OF p FOR SHARE OF m`, s.Project, s.User).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || err == nil && role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	if err != nil {
		return nil, err
	}
	id, changed, err := edit(tx)
	if err != nil {
		return nil, err
	}
	if changed {
		detail := id
		if plugin := r.PathValue("plugin"); plugin != "" {
			detail = plugin + " " + id
		}
		if err = record(tx, s, "automation."+action, detail); err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		a.changed(s.Project)
	}
	return map[string]string{"id": id}, nil
}

func (a *App) automationCreate(r *http.Request, s Scope) (any, error) {
	var data struct {
		RequestID string `json:"request_id"`
		Name      string `json:"name"`
		Keyword   string `json:"keyword"`
		Action    string `json:"action"`
		Value     string `json:"value"`
	}
	if err := decode(r, &data); err != nil {
		return nil, err
	}
	data.Name = strings.TrimSpace(data.Name)
	data.Keyword = strings.TrimSpace(data.Keyword)
	data.RequestID = strings.TrimSpace(data.RequestID)
	data.Value = strings.TrimSpace(data.Value)
	if data.RequestID == "" || !chatText(data.RequestID, 128) || data.Name == "" || !chatText(data.Name, 80) ||
		data.Keyword == "" || !chatText(data.Keyword, 100) || data.Value == "" || !chatText(data.Value, 5000) ||
		data.Action == "tag" && !chatText(data.Value, 64) || (data.Action != "tag" && data.Action != "reply" && data.Action != "note") {
		return nil, problem(400, "Invalid rule")
	}
	return a.editAutomation(r, s, "create", func(tx *sql.Tx) (string, bool, error) {
		id := newID()
		res, err := tx.Exec(`INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(project_id,created_by,request_id) DO NOTHING`,
			s.Project, id, s.User, data.RequestID, data.Name, data.Keyword, data.Action, data.Value)
		if err != nil {
			return "", false, err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 0 && data.Action == "tag" {
			var kind string
			err = tx.QueryRow(`SELECT kind FROM customer_tags WHERE project_id=$1 AND name=$2 FOR SHARE`, s.Project, data.Value).Scan(&kind)
			if err == nil && kind == "manual" {
				return "", false, problem(409, "Manual tags cannot be automated")
			}
		}
		if err != nil || n != 0 {
			return id, true, err
		}
		err = tx.QueryRow(`SELECT id FROM automation_rules
            WHERE project_id=$1 AND created_by=$2 AND request_id=$3 AND name=$4 AND keyword=$5 AND action=$6 AND value=$7
            AND deleted_at IS NULL`, s.Project, s.User, data.RequestID, data.Name, data.Keyword, data.Action, data.Value).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, problem(409, "Request ID already used")
		}
		return id, false, err
	})
}

func (a *App) automationChange(r *http.Request, s Scope) (any, error) {
	action := "delete"
	var data struct {
		Enabled *bool `json:"enabled"`
	}
	if r.Method == "PATCH" {
		if err := decode(r, &data); err != nil {
			return nil, err
		}
		if data.Enabled == nil {
			return nil, problem(400, "Invalid rule")
		}
		action = "disable"
		if *data.Enabled {
			action = "enable"
		}
		if plugin := r.PathValue("plugin"); plugin != "" {
			return a.editAutomation(r, s, "plugin_"+action, func(tx *sql.Tx) (string, bool, error) {
				return setPluginRule(tx, s, plugin, r.PathValue("id"), *data.Enabled)
			})
		}
	}
	return a.editAutomation(r, s, action, func(tx *sql.Tx) (string, bool, error) {
		id := r.PathValue("id")
		var enabled bool
		err := tx.QueryRow(`SELECT enabled FROM automation_rules WHERE project_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, s.Project, id).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, problem(404, "Rule not found")
		}
		if err != nil {
			return "", false, err
		}
		if data.Enabled == nil {
			_, err = tx.Exec(`UPDATE automation_rules SET enabled=false,deleted_at=clock_timestamp() WHERE project_id=$1 AND id=$2`, s.Project, id)
			if err == nil {
				_, err = tx.Exec("DELETE FROM site_plugin_rules WHERE project_id=$1 AND rule_id=$2", s.Project, id)
			}
		} else if *data.Enabled != enabled {
			_, err = tx.Exec("UPDATE automation_rules SET enabled=$3 WHERE project_id=$1 AND id=$2", s.Project, id, *data.Enabled)
		} else {
			return id, false, nil
		}
		return id, true, err
	})
}

type matchedRule struct{ id, owner, action, value string }

type ruleInbox interface {
	addRuleTag(string) (sql.Result, error)
	postRuleMessage(owner string, post chatPost) (chatMessage, error)
	saveRuleRun(rule, incoming, output, outcome string) error
}

// Only freshly inserted website messages enter this code. No network calls
// are allowed in this transaction. Effects and their receipts commit together.
func (c *chatThread) runWebsiteRules(in chatMessage) error {
	rows, err := c.tx.Query(`SELECT r.id,r.created_by,r.action,r.value FROM automation_rules r
        JOIN members m ON m.project_id=r.project_id AND m.user_id=r.created_by AND m.role='owner'
        WHERE r.project_id=$1 AND r.enabled AND r.deleted_at IS NULL AND strpos(lower($2),lower(r.keyword))>0
        ORDER BY r.created_at,r.id FOR SHARE OF r`, c.scope.Project, in.Body)
	if err != nil {
		return err
	}
	return applyWebsiteRules(c, in, rows)
}

func (c *chatThread) addRuleTag(value string) (sql.Result, error) {
	return c.tx.Exec(`UPDATE chat_contacts d SET tags=CASE WHEN $3=ANY(tags) THEN tags ELSE array_append(tags,$3) END
        FROM chat_conversations c WHERE c.project_id=$1 AND c.id=$2 AND d.id=c.contact_id AND d.project_id=c.project_id
        AND (cardinality(d.tags)<20 OR $3=ANY(d.tags))`, c.scope.Project, c.id, value)
}

func (c *chatThread) postRuleMessage(owner string, post chatPost) (chatMessage, error) {
	agent := *c
	agent.scope.User, agent.author = owner, "Automation"
	return agent.insert(post, "")
}

func (c *chatThread) saveRuleRun(rule, incoming, output, outcome string) error {
	_, err := c.tx.Exec(`INSERT INTO automation_runs(project_id,rule_id,incoming_id,output_id,outcome)
        VALUES($1,$2,$3,nullif($4,''),$5)`, c.scope.Project, rule, incoming, output, outcome)
	return err
}

func applyWebsiteRules(inbox ruleInbox, in chatMessage, rows *sql.Rows) error {
	defer rows.Close()
	var rules []matchedRule
	for rows.Next() {
		var rule matchedRule
		if err := rows.Scan(&rule.id, &rule.owner, &rule.action, &rule.value); err != nil {
			return err
		}
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	replied := false
	for _, rule := range rules {
		outcome, output := "applied", ""
		switch {
		case rule.action == "tag":
			changed, err := inbox.addRuleTag(rule.value)
			if err != nil {
				return err
			}
			n, e := changed.RowsAffected()
			if e != nil {
				return e
			}
			if n == 0 {
				outcome = "tag_limit"
			}
		case rule.action == "reply" && replied:
			outcome = "reply_already_sent"
		default:
			kind := "note"
			if rule.action == "reply" {
				kind = "outgoing"
				replied = true
			}
			m, e := inbox.postRuleMessage(rule.owner, chatPost{Kind: kind, Body: rule.value, ClientID: "auto:" + in.ID + ":" + rule.id})
			if e != nil {
				return e
			}
			output = m.ID
		}
		if err := inbox.saveRuleRun(rule.id, in.ID, output, outcome); err != nil {
			return err
		}
	}
	return nil
}
