package main

// A plugin stores its event stream, while the primary inbox persists sessions.
// A close followed by a new start is the only boundary for another reception.
// Channels without a close event can report activity but cannot prove a reopen.
const channelDashboardSQL = `
WITH accounts AS (
 SELECT 'site:'||w.id AS id,'website' AS channel,coalesce(nullif(w.name,''),p.name) AS name,
 w.deleted_at IS NOT NULL AS deleted, true AS segmented
 FROM site_plugins w JOIN projects p ON p.id=w.project_id WHERE w.project_id=$1
 UNION ALL
 SELECT 'social:'||a.id,a.channel,a.name,false,false FROM channel_accounts a
 WHERE a.project_id=$1 AND a.channel IN ('whatsapp','whatsapp_api','line')
), primary_sessions AS (
 SELECT 'site:default' AS account,c.contact_id AS person,ss.started_at AS started,ss.assignee_id AS agent,
 NOT EXISTS (SELECT FROM chat_sessions past WHERE past.project_id=ss.project_id AND past.conversation_id=c.id
  AND (past.started_at,past.id)<(ss.started_at,ss.id)) AS fresh,
 EXISTS(SELECT FROM chat_messages m WHERE m.project_id=$1 AND m.session_id=ss.id AND m.activity='reopen' AND m.user_id IS NULL) AS customer_reopen,
 EXISTS(SELECT FROM chat_messages m WHERE m.project_id=$1 AND m.session_id=ss.id AND m.activity='reopen' AND m.user_id IS NOT NULL) AS staff_reopen
 FROM chat_sessions ss JOIN chat_conversations c ON c.project_id=ss.project_id AND c.id=ss.conversation_id
 WHERE ss.project_id=$1
), plugin_events AS (
 SELECT plugin_id,conversation_id,seq,created_at,kind,activity,user_id,
 count(*) FILTER (WHERE activity='close') OVER (PARTITION BY plugin_id,conversation_id ORDER BY seq
  ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS reception
 FROM site_plugin_messages WHERE project_id=$1 AND (activity IN ('close','reopen') OR kind='incoming' OR (kind='outgoing' AND activity=''))
), extra_sessions AS (
 SELECT 'site:'||e.plugin_id AS account,e.conversation_id AS person,
 min(e.created_at) FILTER (WHERE e.kind='incoming' OR e.activity='reopen') AS started,
 CASE WHEN bool_or(e.activity='close') THEN
   (array_agg(e.user_id ORDER BY e.seq DESC) FILTER (WHERE e.kind='outgoing' OR e.activity='reopen'))[1]
 ELSE t.assignee_id END AS agent,
 e.reception=0 AS fresh, e.reception>0 AND NOT bool_or(e.activity='reopen') AS customer_reopen,
 bool_or(e.activity='reopen') AS staff_reopen
 FROM plugin_events e JOIN site_plugin_threads t ON t.project_id=$1 AND t.plugin_id=e.plugin_id AND t.id=e.conversation_id
 GROUP BY e.plugin_id,e.conversation_id,e.reception,t.assignee_id
), social_events AS (
 SELECT 'social:'||account_id AS account,contact_id AS person,created_at AS started,
 min(created_at) OVER (PARTITION BY account_id,contact_id)=created_at AS fresh
 FROM wa_messages WHERE project_id=$1 AND direction='in' AND state='received'
), all_activity AS (
 SELECT * FROM primary_sessions UNION ALL SELECT * FROM extra_sessions
 UNION ALL SELECT account,person,started,NULL,fresh,false,false FROM social_events
), facts AS (
 SELECT a.*,(started AT TIME ZONE $4)::date AS day FROM all_activity a JOIN accounts p ON p.id=a.account
 WHERE started>=($2::date::timestamp AT TIME ZONE $4) AND started<(($3::date+1)::timestamp AT TIME ZONE $4)
 AND ($5='' OR account=$5)
), totals AS (
 SELECT grouping(day) gd,grouping(agent) ga,grouping(account) gc,day,agent,account,
 count(DISTINCT (account,person)) customers,
 count(DISTINCT (account,person)) FILTER(WHERE fresh) new_customers,
 count(DISTINCT (account,person)) FILTER(WHERE customer_reopen) visitor_returns,
 count(DISTINCT (account,person)) FILTER(WHERE staff_reopen) staff_returns
 FROM facts GROUP BY GROUPING SETS ((),(day),(agent),(account))
)
SELECT json_build_object('from',$2::date,'to',$3::date,'timezone',$4::text,
 'total',(SELECT row_to_json(t) FROM totals t WHERE gd=1 AND ga=1 AND gc=1),
 'days',(SELECT json_agg(json_build_object('day',$2::date+i,'customers',coalesce(t.customers,0),'new_customers',coalesce(t.new_customers,0),
 'visitor_returns',coalesce(t.visitor_returns,0),'staff_returns',coalesce(t.staff_returns,0)) ORDER BY i)
 FROM generate_series(0,$3::date-$2::date) i LEFT JOIN totals t ON t.gd=0 AND t.day=($2::date+i)),
 'accounts',(SELECT json_agg(json_build_object('id',a.id,'channel',a.channel,'name',a.name,'deleted',a.deleted,'segmented',a.segmented,
  'customers',coalesce(t.customers,0),'new_customers',coalesce(t.new_customers,0),
  'visitor_returns',CASE WHEN a.segmented THEN coalesce(t.visitor_returns,0) END,
  'staff_returns',CASE WHEN a.segmented THEN coalesce(t.staff_returns,0) END) ORDER BY a.channel,a.name,a.id)
 FROM accounts a LEFT JOIN totals t ON t.gc=0 AND t.account=a.id),
 'agents',coalesce((SELECT json_agg(json_build_object('agent',u.name,'assignee_id',t.agent,'customers',t.customers,'new_customers',t.new_customers,
 'visitor_returns',t.visitor_returns,'staff_returns',t.staff_returns) ORDER BY t.customers DESC,t.agent)
 FROM totals t LEFT JOIN users u ON t.agent=u.id WHERE ga=0),'[]'))`
