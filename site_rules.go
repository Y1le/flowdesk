package main

import (
	"database/sql"
	"net/http"
)

func (a *App) pluginRuleList(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	plugin := r.PathValue("plugin")
	var id string
	err := a.db.QueryRowContext(r.Context(), `SELECT id FROM site_plugins
        WHERE project_id=$1 AND id=$2 AND id<>'default' AND deleted_at IS NULL`, s.Project, plugin).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, problem(404, "Plugin not found")
	}
	if err != nil {
		return nil, err
	}
	return readWebsiteRules(a.db.QueryContext(r.Context(), `
        SELECT r.id,r.name,r.keyword,r.action,r.value,b.rule_id IS NOT NULL,r.created_at,
          count(e.rule_id) FILTER(WHERE e.outcome='applied'),count(e.rule_id) FILTER(WHERE e.outcome<>'applied')
        FROM automation_rules r
        JOIN members m ON m.project_id=r.project_id AND m.user_id=$2 AND m.role='owner'
        LEFT JOIN site_plugin_rules b ON b.project_id=r.project_id AND b.plugin_id=$3 AND b.rule_id=r.id
        LEFT JOIN site_plugin_rule_runs e ON e.project_id=r.project_id AND e.plugin_id=$3 AND e.rule_id=r.id
          AND e.created_at>=now()-interval '7 days'
        WHERE r.project_id=$1 AND r.deleted_at IS NULL
        GROUP BY r.project_id,r.id,b.rule_id ORDER BY r.created_at,r.id`, s.Project, s.User, plugin))
}

func setPluginRule(tx *sql.Tx, s Scope, plugin, rule string, enabled bool) (string, bool, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM site_plugins WHERE project_id=$1 AND id=$2 AND id<>'default'
        AND deleted_at IS NULL FOR UPDATE`, s.Project, plugin).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, problem(404, "Plugin not found")
	}
	if err != nil {
		return "", false, err
	}
	err = tx.QueryRow(`SELECT id FROM automation_rules WHERE project_id=$1 AND id=$2
        AND deleted_at IS NULL FOR SHARE`, s.Project, rule).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, problem(404, "Rule not found")
	}
	if err != nil {
		return "", false, err
	}
	var res sql.Result
	if enabled {
		res, err = tx.Exec(`INSERT INTO site_plugin_rules(project_id,plugin_id,rule_id,enabled_by)
            VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, s.Project, plugin, rule, s.User)
	} else {
		res, err = tx.Exec("DELETE FROM site_plugin_rules WHERE project_id=$1 AND plugin_id=$2 AND rule_id=$3", s.Project, plugin, rule)
	}
	if err != nil {
		return "", false, err
	}
	n, err := res.RowsAffected()
	return rule, n != 0, err
}

func (c *siteThread) runPluginRules(in chatMessage) error {
	rows, err := c.tx.Query(`SELECT r.id,b.enabled_by,r.action,r.value FROM site_plugin_rules b
        JOIN automation_rules r ON r.project_id=b.project_id AND r.id=b.rule_id
        JOIN members m ON m.project_id=b.project_id AND m.user_id=b.enabled_by AND m.role='owner'
        WHERE b.project_id=$1 AND b.plugin_id=$2 AND r.deleted_at IS NULL AND strpos(lower($3),lower(r.keyword))>0
        ORDER BY r.created_at,r.id FOR SHARE OF r,b`, c.scope.Project, c.plugin, in.Body)
	if err != nil {
		return err
	}
	return applyWebsiteRules(c, in, rows)
}

func (c *siteThread) addRuleTag(value string) (sql.Result, error) {
	return c.tx.Exec(`UPDATE site_plugin_threads SET tags=CASE WHEN $4=ANY(tags) THEN tags ELSE array_append(tags,$4) END
        WHERE project_id=$1 AND plugin_id=$2 AND id=$3 AND (cardinality(tags)<20 OR $4=ANY(tags))`,
		c.scope.Project, c.plugin, c.id, value)
}

func (c *siteThread) postRuleMessage(owner string, post chatPost) (chatMessage, error) {
	agent := *c
	agent.scope.User, agent.author = owner, "Automation"
	return agent.insert(post, "automation")
}

func (c *siteThread) saveRuleRun(rule, incoming, output, outcome string) error {
	_, err := c.tx.Exec(`INSERT INTO site_plugin_rule_runs(project_id,plugin_id,conversation_id,rule_id,incoming_id,output_id,outcome)
        VALUES($1,$2,$3,$4,$5,nullif($6,''),$7)`, c.scope.Project, c.plugin, c.id, rule, incoming, output, outcome)
	return err
}
