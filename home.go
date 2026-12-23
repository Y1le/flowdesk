package main

import (
	"encoding/json"
	"net/http"
)

// Count visitors within their origin. Two different inboxes may use the same
// external identifier without representing the same person.
func (a *App) homeUsage(r *http.Request, s Scope) (any, error) {
	var counts json.RawMessage
	err := a.db.QueryRowContext(r.Context(), `
 WITH scope AS (
   SELECT date_trunc('month',now() AT TIME ZONE p.timezone) AT TIME ZONE p.timezone AS since
   FROM projects p JOIN members m ON m.project_id=p.id WHERE p.id=$1 AND m.user_id=$2
 ), sites AS (
   SELECT id, enabled FROM site_plugins WHERE project_id=$1 AND deleted_at IS NULL AND site_plugin_access($1,id,$2)
 ), channels AS (
   SELECT id, channel FROM channel_accounts WHERE project_id=$1 AND status IN ('active','offline')
    AND (expires_at IS NULL OR expires_at>now()) AND channel_allowed($1,id,$2)
 ), visitors AS (
   SELECT 'main' AS src,c.contact_id FROM chat_conversations c JOIN chat_messages m
    ON (c.project_id,c.id)=(m.project_id,m.conversation_id)
    WHERE c.project_id=$1 AND m.kind='incoming' AND m.created_at BETWEEN (SELECT since FROM scope) AND now()
      AND EXISTS (SELECT FROM sites WHERE id='default')
   UNION
   SELECT 'site:'||m.plugin_id,m.conversation_id FROM site_plugin_messages m JOIN sites s ON s.id=m.plugin_id
    WHERE m.project_id=$1 AND m.kind='incoming' AND m.created_at BETWEEN (SELECT since FROM scope) AND now()
   UNION
   SELECT 'channel:'||m.account_id,m.contact_id FROM wa_messages m JOIN channels c ON c.id=m.account_id
    WHERE m.project_id=$1 AND m.direction='in' AND m.state='received' AND m.created_at BETWEEN (SELECT since FROM scope) AND now()
 )
 SELECT json_build_object('members',(SELECT count(*) FROM members WHERE project_id=$1),
 'sites',(SELECT count(*) FROM sites WHERE enabled),
 'official',(SELECT count(*) FROM channels WHERE channel='whatsapp_api')+(SELECT count(*) FROM sites WHERE enabled),
 'hosted',(SELECT count(*) FROM channels WHERE channel<>'whatsapp_api'),
 'active',(SELECT count(*) FROM visitors),'since',since) FROM scope`, s.Project, s.User).Scan(&counts)
	if err != nil {
		return nil, err
	}
	return counts, nil
}
