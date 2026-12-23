package main

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Consent must be verified by the account provider. A missing record is not opt-in.
// Submit must deduplicate the stable key across all retries, including after crashes.
type campaignProvider interface {
	Consent(ctx context.Context, project, account string, contacts []string) (map[string]string, error)
	Submit(context.Context, campaignDelivery) (string, error)
}
type campaignDelivery struct {
	Project, Account, Contact, Body, Key string
}

func (a *App) processCampaign(ctx context.Context, tx *sql.Tx, project, id, run, account, body string, due time.Time, authorized bool) error {
	rows, err := tx.QueryContext(ctx, `WITH matched AS (INSERT INTO campaign_recipients(project_id,campaign_id,occurrence_id,contact_id,state)
  SELECT o.project_id,o.campaign_id,o.id,c.id,CASE WHEN c.blocked THEN 'blocked' ELSE 'no_consent' END
  FROM campaign_occurrences o JOIN campaign_contacts c ON c.project_id=o.project_id AND c.account_id IS NOT DISTINCT FROM o.account_id
   AND (o.stage_id IS NULL OR c.stage_id=o.stage_id) AND (o.tag='' OR o.tag=ANY(c.tags))
  WHERE o.project_id=$1 AND o.campaign_id=$2 AND o.id=$3 RETURNING contact_id,state) SELECT r.contact_id,r.state,coalesce(p.one_id,''),coalesce(p.phone,'') FROM matched r LEFT JOIN wa_people p ON p.project_id=$1 AND p.account_id=$4 AND p.id=r.contact_id ORDER BY r.contact_id`, project, id, run, account)
	if err != nil {
		return err
	}
	defer rows.Close()
	var contacts []string
	people := campaignIdentities{}
	for rows.Next() {
		var contact, state, person, phone string
		if err = rows.Scan(&contact, &state, &person, &phone); err != nil {
			return err
		}
		if state == "no_consent" {
			contacts = append(contacts, contact)
			if one := strings.ToLower(strings.TrimSpace(person)); one != "" {
				people.link(contact, "id:"+one)
			}
			if number := campaignPhone(phone); number != "" {
				people.link(contact, "phone:"+number)
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if a.campaignProvider == nil || account == "" {
		return nil
	}
	reason := "authorization_required"
	if authorized && strings.TrimSpace(body) != "" {
		reason = "no_consent"
		permissions, e := a.campaignProvider.Consent(ctx, project, account, contacts)
		if e != nil {
			reason = "verification_failed"
		} else {
			optedOut := map[string]bool{}
			seen := map[string]bool{}
			for _, contact := range contacts {
				if permissions[contact] == "unsubscribed" {
					optedOut[people.root("contact:"+contact)] = true
				}
			}
			for _, contact := range contacts {
				var state, receipt string
				person := people.root("contact:" + contact)
				switch {
				case permissions[contact] == "unsubscribed" || optedOut[person]:
					state = "unsubscribed"
				case permissions[contact] == "granted" && seen[person]:
					state = "duplicate"
				case permissions[contact] == "granted":
					seen[person] = true
					key := sum(project + "\x00" + id + "\x00" + due.UTC().Format(time.RFC3339Nano) + "\x00" + contact)
					receipt, err = a.campaignProvider.Submit(ctx, campaignDelivery{project, account, contact, body, key})
					state = "accepted"
					reason = "submitted"
					if err != nil || receipt == "" {
						state = "unknown"
						receipt = ""
					}
				default:
					continue
				}
				_, err = tx.ExecContext(ctx, `UPDATE campaign_recipients SET state=$5,receipt=$6 WHERE project_id=$1 AND campaign_id=$2 AND occurrence_id=$3 AND contact_id=$4`, project, id, run, contact, state, receipt)
				if err != nil {
					return err
				}
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE campaign_occurrences SET reason=$4 WHERE project_id=$1 AND campaign_id=$2 AND id=$3`, project, id, run, reason)
	return err
}

// A shared One ID or phone identifies a person even when a third row joins
// two previously separate groups. Evaluate opt-outs only after all joins.
type campaignIdentities map[string]string

func (groups campaignIdentities) root(key string) string {
	for groups[key] != "" {
		next := groups[key]
		if groups[next] != "" {
			groups[key] = groups[next]
		}
		key = next
	}
	return key
}

func (groups campaignIdentities) link(contact, alias string) {
	a, b := groups.root("contact:"+contact), groups.root(alias)
	if a != b {
		groups[b] = a
	}
}

func campaignPhone(phone string) string {
	number := strings.TrimSpace(phone)
	if len(number) > 0 && number[0] >= '1' && number[0] <= '9' {
		number = "+" + number
	}
	return smsPhone(number)
}
