package main

import (
	"encoding/json"
	"net/http"
	"strings"
)

type chatCommand struct {
	Action   string `json:"action"`
	Version  int64  `json:"version"`
	Assignee string `json:"assignee_id"`
	Seen     *int64 `json:"seen_seq"`
}

func (c *chatThread) markRead(seq int64) (bool, error) {
	res, err := c.tx.Exec(`INSERT INTO chat_reads(project_id,conversation_id,user_id,seen_seq)
        VALUES ($1,$2,$3,$4)
        ON CONFLICT (project_id,conversation_id,user_id) DO UPDATE SET seen_seq=excluded.seen_seq
        WHERE chat_reads.seen_seq<excluded.seen_seq`, c.scope.Project, c.id, c.scope.User, seq)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Per-user operations don't mutate the shared assignment version.
func (c *chatThread) preference(cmd chatCommand) (bool, error) {
	if cmd.Action == "read" {
		var seq int64
		if cmd.Seen != nil && *cmd.Seen < 0 {
			return false, problem(400, "Invalid action")
		}
		err := c.tx.QueryRow(`SELECT coalesce(max(seq),0) FROM chat_messages
            WHERE project_id=$1 AND conversation_id=$2 AND ($3::bigint IS NULL OR seq <= $3)`,
			c.scope.Project, c.id, cmd.Seen).Scan(&seq)
		if err != nil {
			return false, err
		}
		return c.markRead(seq)
	}
	res, err := c.tx.Exec(`INSERT INTO chat_reads(project_id,conversation_id,user_id,muted) VALUES($1,$2,$3,$4)
        ON CONFLICT (project_id,conversation_id,user_id) DO UPDATE SET muted=excluded.muted
        WHERE chat_reads.muted<>excluded.muted`, c.scope.Project, c.id, c.scope.User, cmd.Action == "mute")
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (c *chatThread) transition(cmd chatCommand) error {
	if cmd.Version != c.version {
		return problem(409, "Conversation changed")
	}
	if c.assignee != "" && c.assignee != c.scope.User && c.scope.Role != "owner" {
		return problem(409, "Assigned to another agent")
	}
	if c.status == "closed" && cmd.Action != "reopen" && cmd.Action != "archive" && cmd.Action != "unarchive" {
		return problem(409, "Reopen this conversation first")
	}
	var err error
	var subject string
	switch cmd.Action {
	case "claim":
		if c.status != "unassigned" && c.status != "bot" {
			return problem(409, "Conversation changed")
		}
		err = c.setAssignee(c.scope.User)
	case "assign":
		if c.assignee != "" && c.assignee != cmd.Assignee {
			_, err = c.tx.Exec(`INSERT INTO session_transfers(project_id,session_id,from_id,to_id,operator_id)
				VALUES($1,$2,$3,$4,$5)`, c.scope.Project, c.session, c.assignee, cmd.Assignee, c.scope.User)
			if err != nil {
				return err
			}
		}
		subject = c.targetName
		err = c.setAssignee(cmd.Assignee)
	case "unassign":
		err = c.setAssignee("")
	case "close":
		c.status = "closed"
		_, err = c.tx.Exec(`UPDATE chat_sessions SET closed_at=clock_timestamp()
            WHERE project_id=$1 AND conversation_id=$2 AND id=$3 AND closed_at IS NULL`, c.scope.Project, c.id, c.session)
	case "reopen":
		if c.status != "closed" {
			return problem(409, "Conversation changed")
		}
		c.archived = false
		c.status = "open"
		c.assignee = c.scope.User
		err = c.startSession()
	case "archive", "unarchive":
		c.archived = cmd.Action == "archive"
	default:
		return problem(400, "Invalid action")
	}
	if err != nil {
		return err
	}
	if err = c.activity(cmd.Action, subject); err != nil {
		return err
	}
	return c.save(cmd.Action)
}

func (a *App) chatAction(r *http.Request, s Scope) (any, error) {
	var cmd chatCommand
	if err := decode(r, &cmd); err != nil {
		return nil, err
	}
	if cmd.Action == "assign" && cmd.Assignee == "" {
		return nil, problem(400, "Invalid action")
	}
	if cmd.Action != "assign" {
		cmd.Assignee = ""
	}
	return a.staffCommand(r, s, cmd.Assignee, func(c *chatThread) (any, string, error) {
		event := cmd.Action
		switch cmd.Action {
		case "mute", "unmute", "read":
			updated, err := c.preference(cmd)
			if err != nil {
				return nil, "", err
			}
			if !updated {
				event = ""
			}
		default:
			if err := c.transition(cmd); err != nil {
				return nil, "", err
			}
		}
		return map[string]any{"version": c.version, "status": c.status}, event, nil
	})
}

func (a *App) chatContact(r *http.Request, s Scope) (any, error) {
	var patch struct {
		Name  *string   `json:"name"`
		Email *string   `json:"email"`
		Tags  *[]string `json:"tags"`
		Note  *string   `json:"note"`
	}
	if err := decode(r, &patch); err != nil {
		return nil, err
	}
	if patch.Name == nil && patch.Email == nil && patch.Tags == nil && patch.Note == nil {
		return nil, problem(400, "Invalid contact details")
	}
	var tagsJSON *string
	if patch.Tags != nil {
		seen := map[string]bool{}
		tags := []string{}
		for _, tag := range *patch.Tags {
			tag = strings.TrimSpace(tag)
			if tag == "" || seen[tag] {
				continue
			}
			if len(tags) == 20 || !chatText(tag, 64) {
				return nil, problem(400, "Invalid contact details")
			}
			seen[tag] = true
			tags = append(tags, tag)
		}
		raw, err := json.Marshal(tags)
		if err != nil {
			return nil, err
		}
		txt := string(raw)
		tagsJSON = &txt
	}
	if patch.Note != nil && !chatText(*patch.Note, 2000) {
		return nil, problem(400, "Invalid contact details")
	}
	return a.staffCommand(r, s, "", func(c *chatThread) (any, string, error) {
		var profile chatProfile
		var id string
		err := c.tx.QueryRow(`SELECT d.id,d.name,d.email FROM chat_contacts d
            JOIN chat_conversations c ON (c.project_id,c.contact_id)=(d.project_id,d.id)
            WHERE c.project_id=$1 AND c.id=$2 FOR UPDATE OF d`, s.Project, c.id).Scan(&id, &profile.Name, &profile.Email)
		if err != nil {
			return nil, "", err
		}
		if patch.Name != nil {
			profile.Name = *patch.Name
		}
		if patch.Email != nil {
			profile.Email = *patch.Email
		}
		if err := profile.normalize(); err != nil {
			return nil, "", err
		}
		_, err = c.tx.Exec(`UPDATE chat_contacts SET name=$3,email=$4,
            tags=CASE WHEN $5::jsonb IS NULL THEN tags ELSE ARRAY(SELECT jsonb_array_elements_text($5::jsonb)) END,
            note=coalesce($6,note) WHERE project_id=$1 AND id=$2`, s.Project, id, profile.Name, profile.Email, tagsJSON, patch.Note)
		return map[string]bool{"ok": true}, "contact", err
	})
}
