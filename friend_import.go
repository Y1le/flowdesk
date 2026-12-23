package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

func (a *App) friendImportRoutes(m *http.ServeMux) {
	const root = "/api/projects/{project}/friend-imports"
	a.project(m, "GET "+root, a.friendList)
	a.project(m, "GET "+root+"/{id}", a.friendDetail)
	a.project(m, "POST "+root+"/preview", a.friendPreview)
	a.project(m, "POST "+root, a.friendSave)
	a.project(m, "POST "+root+"/exclude", a.friendExclude)
}

type friendRow struct {
	Line   int    `json:"line"`
	Phone  string `json:"phone"`
	Status string `json:"status"`
}

var friendDigits = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

func friendPhone(raw string) string {
	n := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(raw))
	if strings.HasPrefix(n, "00") {
		n = "+" + n[2:]
	}
	if !friendDigits.MatchString(n) {
		return ""
	}
	return n
}

func friendParse(raw string) ([]friendRow, error) {
	bad := problem(400, "Invalid CSV, expected 1-500 records")
	if len(raw) > 192*1024 || strings.ContainsAny(raw, "\x00\uFFFD") || !utf8.ValidString(raw) {
		return nil, bad
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\uFEFF")))
	reader.FieldsPerRecord = -1
	h, err := reader.Read()
	if err != nil || len(h) != 1 || h[0] != "phone" {
		return nil, bad
	}
	var rows []friendRow
	for {
		f, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil || len(rows) >= 500 {
			return nil, bad
		}
		line, _ := reader.FieldPos(0)
		row := friendRow{Line: line, Status: "columns"}
		if len(f) == 1 {
			row.Phone = friendPhone(f[0])
			if row.Phone == "" {
				row.Status = "phone"
			} else {
				row.Status = "waiting"
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, bad
	}
	return rows, nil
}

func (a *App) friendTx(ctx context.Context, s Scope, write bool) (*sql.Tx, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	lock := " FOR SHARE OF p,m"
	if write {
		lock = " FOR UPDATE OF p FOR SHARE OF m"
	}
	var id string
	err = tx.QueryRowContext(ctx, `SELECT p.id FROM projects p JOIN members m ON m.project_id=p.id
  WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'`+lock, s.Project, s.User).Scan(&id)
	if err != nil {
		tx.Rollback()
		if err == sql.ErrNoRows {
			return nil, problem(403, "Owner access required")
		}
		return nil, err
	}
	return tx, nil
}

func (a *App) friendList(r *http.Request, s Scope) (any, error) {
	tx, err := a.friendTx(r.Context(), s, false)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 || page > 1000000 {
		page = 1
	}
	var out json.RawMessage
	err = tx.QueryRow(`WITH batches AS (
  SELECT b.id,b.created_at,u.name AS creator FROM friend_batches b JOIN users u ON u.id=b.actor_id
  WHERE b.project_id=$1 ORDER BY b.created_at DESC,b.id DESC LIMIT 20 OFFSET $2
 ), items AS (
  SELECT b.*,count(*) AS total,count(*) FILTER(WHERE r.status='waiting') AS waiting,
   count(*) FILTER(WHERE r.status='added') AS added,count(*) FILTER(WHERE r.status='unknown') AS unknown,
   count(*) FILTER(WHERE r.status='failed') AS failed
  FROM batches b JOIN friend_rows r ON r.project_id=$1 AND r.batch_id=b.id GROUP BY b.id,b.created_at,b.creator
 )
 SELECT jsonb_build_object('provider_ready',false,'total',(SELECT count(*) FROM friend_batches WHERE project_id=$1),
  'exclusions',(SELECT count(*) FROM friend_exclusions WHERE project_id=$1),
  'items',coalesce(jsonb_agg(items ORDER BY created_at DESC,id DESC),'[]')) FROM items`, s.Project, (page-1)*20).Scan(&out)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (a *App) friendDetail(r *http.Request, s Scope) (any, error) {
	tx, err := a.friendTx(r.Context(), s, false)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return friendRead(tx, s.Project, r.PathValue("id"), false)
}

func friendRead(tx *sql.Tx, project, id string, replay bool) (any, error) {
	var out json.RawMessage
	err := tx.QueryRow(`SELECT jsonb_build_object('id',b.id,'created_at',b.created_at,'creator',u.name,'authorized',b.authorized,'replay',$3::boolean,
 'rows',(SELECT jsonb_agg(jsonb_build_object('line',line,'phone',phone,'status',status,'failure',failure,
 'updated_at',updated_at) ORDER BY line)
 FROM friend_rows r WHERE r.project_id=b.project_id AND r.batch_id=b.id))
 FROM friend_batches b JOIN users u ON u.id=b.actor_id WHERE b.project_id=$1 AND b.id=$2`, project, id, replay).Scan(&out)
	if err == sql.ErrNoRows {
		return nil, problem(404, "Batch not found")
	}
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (a *App) friendPreview(r *http.Request, s Scope) (any, error) {
	return a.friendImport(r, s, false)
}
func (a *App) friendSave(r *http.Request, s Scope) (any, error) { return a.friendImport(r, s, true) }

func (a *App) friendImport(r *http.Request, s Scope, save bool) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var in struct {
		CSV        string `json:"csv"`
		Preview    string `json:"preview"`
		Authorized bool   `json:"authorized"`
	}
	if decode(r, &in) != nil || save && (in.Preview == "" || !in.Authorized) {
		return nil, problem(400, "CSV, preview and explicit batch consent required")
	}
	in.CSV = strings.ReplaceAll(strings.TrimPrefix(in.CSV, "\uFEFF"), "\r\n", "\n")
	rows, err := friendParse(in.CSV)
	if err != nil {
		return nil, err
	}
	digest := sum(in.CSV)
	tx, err := a.friendTx(r.Context(), s, save)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRow("SELECT id FROM friend_batches WHERE project_id=$1 AND digest=$2", s.Project, digest).Scan(&id)
	if err == nil {
		return friendRead(tx, s.Project, id, true)
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	var phones []string
	for _, row := range rows {
		if row.Status == "waiting" {
			phones = append(phones, row.Phone)
		}
	}
	exists, err := tx.Query(`SELECT phone,'excluded' FROM friend_exclusions WHERE project_id=$1 AND phone=ANY($2)
 UNION ALL SELECT phone,'duplicate' FROM friend_rows WHERE project_id=$1 AND phone=ANY($2)
 AND status IN ('waiting','unknown','failed','added')`, s.Project, phones)
	if err != nil {
		return nil, err
	}
	defer exists.Close()
	seen := map[string]string{}
	for exists.Next() {
		var n, status string
		if err = exists.Scan(&n, &status); err != nil {
			return nil, err
		}
		if seen[n] != "excluded" {
			seen[n] = status
		}
	}
	if err = exists.Err(); err != nil {
		return nil, err
	}
	for i, row := range rows {
		if row.Status != "waiting" {
			continue
		}
		if prior := seen[row.Phone]; prior != "" {
			rows[i].Status = prior
		} else {
			seen[row.Phone] = "duplicate"
		}
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	preview := sum(s.Project + "\x00" + s.User + "\x00" + digest + "\x00" + string(data))
	if !save {
		return result{"rows": rows, "preview": preview}, tx.Commit()
	}
	if in.Preview != preview {
		return nil, problem(409, "Import changed, preview again")
	}
	id = newID()
	if _, err = tx.Exec("INSERT INTO friend_batches(project_id,id,actor_id,digest,authorized) VALUES($1,$2,$3,$4,true)", s.Project, id, s.User, digest); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(`INSERT INTO friend_rows(project_id,batch_id,line,phone,status)
 SELECT $1,$2,x.* FROM jsonb_to_recordset($3::jsonb) AS x(line int,phone text,status text)`, s.Project, id, string(data)); err != nil {
		return nil, err
	}
	if err = record(tx, s, "friend.import", id); err != nil {
		return nil, err
	}
	return friendRead(tx, s.Project, id, false)
}

func (a *App) friendExclude(r *http.Request, s Scope) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	var in struct {
		Phone string `json:"phone"`
	}
	if decode(r, &in) != nil {
		return nil, problem(400, "Invalid request")
	}
	phone := friendPhone(in.Phone)
	if phone == "" {
		return nil, problem(400, "Invalid phone")
	}
	tx, err := a.friendTx(r.Context(), s, true)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec("INSERT INTO friend_exclusions(project_id,phone,actor_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", s.Project, phone, s.User)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 1 {
		if _, err = tx.Exec(`UPDATE friend_rows SET status='excluded',updated_at=clock_timestamp()
    WHERE project_id=$1 AND phone=$2 AND status='waiting'`, s.Project, phone); err != nil {
			return nil, err
		}
		if err = record(tx, s, "friend.exclude", "WhatsApp"); err != nil {
			return nil, err
		}
	}
	return result{"excluded": true}, tx.Commit()
}

// The browser cannot supply an account, mark success or trigger an external call.
type friendAdapter interface {
	AuthorizedWhatsApp(context.Context, string) (HostedAccount, error)
	LookupFriend(context.Context, HostedAccount, string) (friendReceipt, error)
}
type friendReceipt struct {
	ID, Request, Failure string
	Added                bool
}
type friendItem struct {
	Project, Batch string
	Line           int
}

func (x friendItem) request() string { return "friend-" + x.Batch + "-" + strconv.Itoa(x.Line) }

// Claim once before a future authorized adapter sends anything. A lost response
// (including a crash after the claim) must be looked up, never dispatched again.
func (a *App) friendClaim(ctx context.Context, x friendItem, provider friendAdapter) (string, error) {
	if provider == nil {
		return "", problem(409, "Authorized account required")
	}
	account, err := provider.AuthorizedWhatsApp(ctx, x.Project)
	if err != nil {
		return "", err
	}
	if account.ProjectID != x.Project || account.Channel != "whatsapp" || account.ExternalID == "" {
		return "", problem(409, "Authorized account required")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var phone string
	err = tx.QueryRow("SELECT id FROM projects WHERE id=$1 FOR UPDATE", x.Project).Scan(&phone)
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(`UPDATE friend_rows r SET status='unknown',account_id=$4,updated_at=clock_timestamp()
  FROM friend_batches b JOIN members m ON m.project_id=b.project_id AND m.user_id=b.actor_id AND m.role='owner'
  WHERE b.project_id=r.project_id AND b.id=r.batch_id AND b.authorized
  AND r.project_id=$1 AND r.batch_id=$2 AND r.line=$3 AND r.status='waiting'
  AND NOT EXISTS(SELECT FROM friend_exclusions e WHERE e.project_id=r.project_id AND e.phone=r.phone)
  RETURNING r.phone`, x.Project, x.Batch, x.Line, account.ExternalID).Scan(&phone)
	if err == sql.ErrNoRows {
		return "", problem(409, "Row unavailable")
	}
	if err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return phone, nil
}

func (a *App) friendReconcile(ctx context.Context, x friendItem, provider friendAdapter) error {
	if provider == nil {
		return problem(409, "Authorized account required")
	}
	account, err := provider.AuthorizedWhatsApp(ctx, x.Project)
	if err != nil {
		return err
	}
	if account.ProjectID != x.Project || account.Channel != "whatsapp" || account.ExternalID == "" {
		return problem(409, "Authorized account required")
	}
	var eligible bool
	err = a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM friend_rows
   WHERE project_id=$1 AND batch_id=$2 AND line=$3 AND account_id=$4 AND status='unknown')`, x.Project, x.Batch, x.Line, account.ExternalID).Scan(&eligible)
	if err != nil || !eligible {
		return err
	}
	receipt, err := provider.LookupFriend(ctx, account, x.request())
	if err != nil {
		return err
	}
	if receipt.Request != x.request() || receipt.ID == "" || !chatText(receipt.ID, 200) {
		return problem(409, "Unverified result")
	}
	status := "added"
	if !receipt.Added {
		switch receipt.Failure {
		case "permission", "unreachable", "rejected", "limit":
			status = "failed"
		default:
			return problem(409, "Unverified result")
		}
	} else if receipt.Failure != "" {
		return problem(409, "Unverified result")
	}
	_, err = a.db.ExecContext(ctx, `UPDATE friend_rows SET status=$5,receipt=$6,failure=nullif($7,''),updated_at=clock_timestamp()
 WHERE project_id=$1 AND batch_id=$2 AND line=$3 AND account_id=$4 AND status='unknown'`,
		x.Project, x.Batch, x.Line, account.ExternalID, status, receipt.ID, receipt.Failure)
	return err
}
