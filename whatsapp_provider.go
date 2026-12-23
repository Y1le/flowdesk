package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Verify must authenticate the original bytes, bind the provider identity,
// validate event freshness and distinguish a delivery receipt from a message.
// Send must check consent, channel policy and authorization before submission.
// Ambiguous results are reconciled by signed callback, never by resending.
type WhatsAppProvider interface {
	Verify(*http.Request) (WhatsAppEvent, error)
	Send(context.Context, WhatsAppReply) (WhatsAppDelivery, error)
}
type WhatsAppEvent struct {
	Provider, Channel, Account, EventID                                    string
	ExternalID, Name, Phone, OneID, Language, Country, Group, Source, Body string
	Delivery                                                               *WhatsAppDelivery
}
type WhatsAppReply struct {
	Project, Account, Provider, Channel, SecretRef, ExternalID, RequestID, Body string
}
type WhatsAppDelivery struct{ RequestID, State, Receipt string }

func (w *waService) receive(r *http.Request) (any, error) {
	return w.receiveChannel(r, false)
}

func (w *waService) receiveChannel(r *http.Request, line bool) (any, error) {
	if w.provider == nil {
		return nil, problem(503, "Provider unavailable")
	}
	ev, e := w.provider.Verify(r)
	if e != nil {
		return nil, problem(401, "Invalid provider signature")
	}
	if (line && ev.Channel != "line") || (!line && ev.Channel != "whatsapp" && ev.Channel != "whatsapp_api") || ev.Account == "" || ev.Provider == "" || ev.EventID == "" || !chatText(ev.EventID, 160) {
		return nil, problem(400, "Invalid event")
	}
	if p, ok := w.provider.(ChannelBotProvider); ok && !p.Supports(ev.Provider, ev.Channel) {
		return nil, problem(403, "Provider unavailable for this channel")
	}
	tx, e := w.db.BeginTx(r.Context(), nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var project, account string
	e = tx.QueryRow(`SELECT project_id,id FROM channel_accounts WHERE provider=$1 AND channel=$2 AND external_id=$3
 AND status='active' AND (expires_at IS NULL OR expires_at>now()) FOR SHARE`, ev.Provider, ev.Channel, ev.Account).Scan(&project, &account)
	if e == sql.ErrNoRows {
		return nil, problem(403, "Inactive channel")
	}
	if e != nil {
		return nil, e
	}
	if ev.Delivery != nil {
		d := *ev.Delivery
		if !d.valid() || d.State == "unknown" {
			return nil, problem(400, "Invalid delivery")
		}
		var id, previous, ref string
		e = tx.QueryRow("SELECT id,state,receipt FROM wa_messages WHERE project_id=$1 AND account_id=$2 AND request_id=$3 AND direction='out' FOR UPDATE", project, account, d.RequestID).Scan(&id, &previous, &ref)
		if e == sql.ErrNoRows {
			return nil, problem(404, "Unknown reply")
		}
		if e != nil {
			return nil, e
		}
		if previous == d.State && ref == d.Receipt {
			return result{"duplicate": true}, nil
		}
		if previous == "failed" || previous == "delivered" || (previous == "accepted" && (d.State == "accepted" || ref != d.Receipt)) {
			return nil, problem(409, "Receipt conflict")
		}
		_, e = tx.Exec("UPDATE wa_messages SET state=$3,receipt=$4 WHERE project_id=$1 AND id=$2", project, id, d.State, d.Receipt)
		if e == nil && previous != "accepted" && d.State != "failed" {
			e = waSent(r.Context(), tx, project, id)
		}
		if e == nil {
			e = openProviderEvent(r.Context(), tx, project, "message.result", id, "wa:"+id+":"+d.State)
		}
		if e == nil {
			e = signal(tx, project)
		}
		if e != nil {
			return nil, e
		}
		return result{"id": id}, tx.Commit()
	}
	for _, v := range []string{ev.ExternalID, ev.Name, ev.Phone, ev.OneID, ev.Language, ev.Country, ev.Group, ev.Source} {
		if !chatText(v, 160) {
			return nil, problem(400, "Invalid profile")
		}
	}
	if strings.TrimSpace(ev.ExternalID) == "" || strings.TrimSpace(ev.Body) == "" || !chatText(ev.Body, 10000) {
		return nil, problem(400, "Invalid message")
	}
	if ev.Name == "" {
		ev.Name = ev.ExternalID
	}
	var person string
	e = tx.QueryRow(`INSERT INTO wa_people(project_id,account_id,id,external_id,name,phone,one_id,language,country,source_group,source,last_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,now())
 ON CONFLICT(project_id,account_id,external_id) DO UPDATE SET
 name=CASE WHEN excluded.name=excluded.external_id THEN wa_people.name ELSE excluded.name END,
 phone=coalesce(nullif(excluded.phone,''),wa_people.phone),one_id=coalesce(nullif(excluded.one_id,''),wa_people.one_id),
 language=coalesce(nullif(excluded.language,''),wa_people.language),country=coalesce(nullif(excluded.country,''),wa_people.country),
 source_group=coalesce(nullif(excluded.source_group,''),wa_people.source_group),source=coalesce(nullif(excluded.source,''),wa_people.source),
 last_at=greatest(wa_people.last_at,now()),version=wa_people.version+1 RETURNING id`, project, account, newID(), ev.ExternalID, ev.Name, ev.Phone, ev.OneID, ev.Language, ev.Country, ev.Group, ev.Source).Scan(&person)
	if e != nil {
		return nil, e
	}
	id := newID()
	res, e := tx.Exec(`INSERT INTO wa_messages(project_id,account_id,contact_id,id,request_id,body,direction,state)
 VALUES($1,$2,$3,$4,$5,$6,'in','received') ON CONFLICT DO NOTHING`, project, account, person, id, ev.EventID, ev.Body)
	if e != nil {
		return nil, e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Roll back the provisional profile update as well.
		return result{"duplicate": true}, nil
	}
	if botHumanRequest(ev.Body) {
		if e = channelBotHumanRequest(tx, project, id); e != nil {
			return nil, e
		}
	}
	if e = openProviderEvent(r.Context(), tx, project, "message.received", id, "wa:"+id); e == nil {
		e = signal(tx, project)
	}
	if e != nil {
		return nil, e
	}
	return result{"id": id, "contact": person}, tx.Commit()
}

func (w *waService) history(r *http.Request, s Scope) (any, error) {
	offset, e := strconv.Atoi("0" + r.URL.Query().Get("offset"))
	if e != nil || offset < 0 || offset > 100000000 {
		return nil, problem(400, "Invalid offset")
	}
	var messages json.RawMessage
	e = w.db.QueryRowContext(r.Context(), `SELECT coalesce((SELECT json_agg(x) FROM (
 SELECT m.id,m.body,m.direction,m.state,m.created_at,u.name AS actor FROM wa_messages m LEFT JOIN users u ON u.id=m.actor
 WHERE m.project_id=c.project_id AND m.contact_id=c.id ORDER BY m.created_at DESC,m.id DESC LIMIT 100 OFFSET $4)x),'[]')`+waReadable+
		" AND c.id=$3", s.Project, s.User, r.PathValue("contact"), offset).Scan(&messages)
	if e == sql.ErrNoRows {
		return nil, problem(404, "Contact unavailable")
	}
	return result{"items": messages}, e
}
func (d WhatsAppDelivery) valid() bool {
	return d.RequestID != "" && chatText(d.RequestID, 100) && chatText(d.Receipt, 160) && d.Receipt != "" && (d.State == "accepted" || d.State == "failed" || d.State == "delivered")
}
func (w *waService) reply(r *http.Request, s Scope) (any, error) {
	return w.replyChannel(r, s, "")
}

func (w *waService) replyChannel(r *http.Request, s Scope, lineAccount string) (any, error) {
	var in struct {
		Request string `json:"request_id"`
		Body    string `json:"body"`
	}
	if decode(r, &in) != nil || len(in.Request) != 32 || !chatText(in.Request, 32) || strings.TrimSpace(in.Body) == "" || !chatText(in.Body, 4000) {
		return nil, problem(400, "Invalid message")
	}
	person := r.PathValue("contact")
	tx, e := w.begin(r, s)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	send := WhatsAppReply{Project: s.Project, RequestID: in.Request, Body: in.Body}
	var account string
	var version int
	e = tx.QueryRow(`SELECT a.id,a.provider,a.channel,a.external_id,a.secret_ref,c.external_id,a.version
 FROM wa_people c JOIN channel_accounts a ON a.project_id=c.project_id AND a.id=c.account_id
 WHERE c.project_id=$1 AND channel_allowed(c.project_id,c.account_id,$2) AND c.id=$3
 AND (($4='' AND a.channel IN ('whatsapp','whatsapp_api')) OR ($4<>'' AND a.channel='line' AND a.id=$4))
 AND a.status='active' AND (a.expires_at IS NULL OR a.expires_at>now()) FOR SHARE OF a`, s.Project, s.User, person, lineAccount).Scan(&account, &send.Provider, &send.Channel, &send.Account, &send.SecretRef, &send.ExternalID, &version)
	if e == sql.ErrNoRows {
		return nil, problem(404, "Contact unavailable")
	}
	if e != nil {
		return nil, e
	}
	if w.provider == nil || send.SecretRef == "" {
		return nil, problem(503, "Provider unavailable")
	}
	if p, ok := w.provider.(ChannelBotProvider); ok && !p.Supports(send.Provider, send.Channel) {
		return nil, problem(503, "Provider unavailable for this channel")
	}
	id := newID()
	res, e := tx.Exec(`INSERT INTO wa_messages(project_id,account_id,contact_id,id,request_id,actor,body,direction,state)
 VALUES($1,$2,$3,$4,$5,$6,$7,'out','pending') ON CONFLICT DO NOTHING`, s.Project, account, person, id, in.Request, s.User, in.Body)
	if e != nil {
		return nil, e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var state string
		e = tx.QueryRow(`SELECT id,state FROM wa_messages WHERE project_id=$1 AND account_id=$2 AND contact_id=$3 AND request_id=$4 AND actor=$5 AND body=$6 AND direction='out'`, s.Project, account, person, in.Request, s.User, in.Body).Scan(&id, &state)
		if e == sql.ErrNoRows {
			return nil, problem(409, "Request already used")
		}
		return result{"id": id, "state": state, "duplicate": true}, e
	}
	action := "whatsapp.reply"
	if lineAccount != "" {
		action = "line.reply"
	}
	if e = record(tx, s, action, id); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	var active bool
	e = w.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT FROM channel_accounts WHERE project_id=$1 AND id=$2 AND channel_allowed(project_id,id,$3) AND status='active' AND version=$4 AND (expires_at IS NULL OR expires_at>now()))`, s.Project, account, s.User, version).Scan(&active)
	d := WhatsAppDelivery{State: "failed"}
	if e == nil && active {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		d, e = w.provider.Send(ctx, send)
		cancel()
		if e != nil || !d.valid() || d.RequestID != in.Request {
			d = WhatsAppDelivery{State: "unknown"}
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	final, e := w.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer final.Rollback()
	res, e = final.Exec(`UPDATE wa_messages SET state=$3,receipt=$4 WHERE project_id=$1 AND id=$2 AND state='pending'`, s.Project, id, d.State, d.Receipt)
	if e != nil {
		return nil, e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		e = final.QueryRow("SELECT state FROM wa_messages WHERE project_id=$1 AND id=$2", s.Project, id).Scan(&d.State)
		if e != nil {
			return nil, e
		}
	}
	if d.State == "accepted" || d.State == "delivered" {
		if e = waSent(ctx, final, s.Project, id); e != nil {
			return nil, e
		}
	}
	if e = signal(final, s.Project); e != nil {
		return nil, e
	}
	return result{"state": d.State, "id": id}, final.Commit()
}
func waSent(ctx context.Context, tx *sql.Tx, p, id string) error {
	_, e := tx.Exec(`UPDATE wa_people c SET last_at=greatest(c.last_at,m.created_at) FROM wa_messages m WHERE m.project_id=$1 AND m.id=$2 AND c.project_id=m.project_id AND c.id=m.contact_id`, p, id)
	if e != nil {
		return e
	}
	return openProviderEvent(ctx, tx, p, "message.sent", id, "wa:"+id+":sent")
}
