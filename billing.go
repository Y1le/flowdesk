package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Only a trusted adapter may supply products or convert a signed provider
// payload into a verified payment. Never decode a request into verifiedPayment.
type paymentAdapter interface {
	Provider() string
	Catalog(ctx context.Context, project string) ([]creditProduct, error)
	CheckoutURL(ctx context.Context, order creditOrder) (string, error)
	Verify(ctx context.Context, headers http.Header, rawBody []byte) (verifiedPayment, error)
}

type creditProduct struct {
	ProductID   string `json:"product_id"`
	Currency    string `json:"currency"`
	AmountMinor int64  `json:"amount_minor"`
	Credits     int64  `json:"credits"`
}

type creditOrder struct {
	creditProduct
	ID       string    `json:"id"`
	Project  string    `json:"project_id"`
	Provider string    `json:"provider"`
	State    string    `json:"state"`
	Created  time.Time `json:"created_at"`
}

// A refund notice represents a provider-confirmed full refund of the original
// charge. Partial refunds require a separate product policy.
type verifiedPayment struct {
	Provider, EventID, OrderID, TransactionID, RefundID, Currency string
	AmountMinor                                                   int64
}

const maxCreditValue int64 = 1<<53 - 1

var creditCurrency = regexp.MustCompile("^[A-Z]{3}$")

func creditKey(v string) bool {
	return v != "" && len(v) <= 250 && strings.TrimSpace(v) == v && !strings.ContainsRune(v, 0)
}
func (p creditProduct) valid() bool {
	return creditKey(p.ProductID) && p.Credits > 0 && p.Credits <= maxCreditValue &&
		p.AmountMinor > 0 && p.AmountMinor <= maxCreditValue && creditCurrency.MatchString(p.Currency)
}

type creditAccount struct {
	Balance int64 `json:"balance"`
	Held    int64 `json:"held"`
}

type creditTx struct {
	*sql.Tx
	creditAccount
	project string
	changed bool
}

// Serialize only mutations of the same project. No network calls inside fn.
func (a *App) withCreditLock(ctx context.Context, project string, fn func(*creditTx) error) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO credit_accounts(project_id) VALUES($1) ON CONFLICT DO NOTHING`, project); err != nil {
		return err
	}
	c := &creditTx{Tx: tx, project: project}
	err = tx.QueryRowContext(ctx, `SELECT balance,held FROM credit_accounts WHERE project_id=$1 FOR UPDATE`, project).Scan(&c.Balance, &c.Held)
	if err != nil {
		return err
	}
	if err = fn(c); err != nil {
		return err
	}
	if c.changed {
		if err = signal(tx, project); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if c.changed {
		a.changed(project)
	}
	return nil
}

func (c *creditTx) record(ctx context.Context, kind, order, ref string, delta, heldDelta int64) error {
	balance, held := c.Balance+delta, c.Held+heldDelta
	if balance < 0 {
		return problem(409, "Insufficient project credits")
	}
	if held < 0 || balance+held > maxCreditValue {
		return problem(409, "Invalid project balance")
	}
	_, err := c.ExecContext(ctx, `UPDATE credit_accounts SET balance=$2,held=$3 WHERE project_id=$1`, c.project, balance, held)
	if err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO credit_ledger(project_id,kind,order_id,hold_ref,delta,held_delta,balance,held)
        VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),$5,$6,$7,$8)`, c.project, kind, order, ref, delta, heldDelta, balance, held)
	if err != nil {
		return err
	}
	c.Balance, c.Held, c.changed = balance, held, true
	return nil
}

const creditOrderCols = `id,project_id,provider,product_id,currency,amount_minor,credits,state,created_at`

func (o *creditOrder) columns() []any {
	return []any{&o.ID, &o.Project, &o.Provider, &o.ProductID, &o.Currency, &o.AmountMinor, &o.Credits, &o.State, &o.Created}
}

// Recheck the initiating member in the transaction. Revoking a membership
// cannot race a delayed job into using the project's credits.
func (c *creditTx) member(ctx context.Context, user string, requireOwner bool) error {
	var role string
	err := c.QueryRowContext(ctx, "SELECT role FROM members WHERE project_id=$1 AND user_id=$2 FOR SHARE", c.project, user).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && requireOwner && role != "owner") {
		return problem(403, "Project access denied")
	}
	return err
}

func (a *App) pendingCreditOrder(ctx context.Context, s Scope, request, provider string, p creditProduct) (creditOrder, error) {
	var o creditOrder
	if s.Role != "owner" {
		return o, problem(403, "Project owner required")
	}
	if !creditKey(request) || !creditKey(provider) || !p.valid() {
		return o, problem(400, "Invalid credit order")
	}
	err := a.withCreditLock(ctx, s.Project, func(c *creditTx) error {
		if err := c.member(ctx, s.User, true); err != nil {
			return err
		}
		var creator string
		err := c.QueryRowContext(ctx, `SELECT `+creditOrderCols+`,user_id FROM credit_orders WHERE project_id=$1 AND request_id=$2`, s.Project, request).Scan(append(o.columns(), &creator)...)
		if err == nil {
			if creator != s.User || o.creditProduct != p || o.Provider != provider {
				return problem(409, "Order key already used")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		c.changed = true
		return c.QueryRowContext(ctx, `INSERT INTO credit_orders(id,project_id,user_id,request_id,provider,product_id,currency,amount_minor,credits)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+creditOrderCols, newID(), s.Project, s.User, request, provider, p.ProductID, p.Currency, p.AmountMinor, p.Credits).Scan(o.columns()...)
	})
	return o, err
}

// Trust the project's identity from the immutable order only. Both callback
// and provider reconciliation must use this same transition.
func (a *App) applyVerifiedPayment(ctx context.Context, n verifiedPayment) error {
	if !creditKey(n.OrderID) || !creditKey(n.TransactionID) || !creditKey(n.EventID) || !creditKey(n.Provider) ||
		n.AmountMinor <= 0 || (n.RefundID != "" && !creditKey(n.RefundID)) {
		return problem(400, "Invalid payment notice")
	}
	var project string
	err := a.db.QueryRowContext(ctx, `SELECT project_id FROM credit_orders WHERE id=$1 AND provider=$2`, n.OrderID, n.Provider).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(404, "Unknown credit order")
	}
	if err != nil {
		return err
	}
	return a.withCreditLock(ctx, project, func(c *creditTx) error {
		var o creditOrder
		var transaction, refund string
		err := c.QueryRowContext(ctx, `SELECT `+creditOrderCols+`,COALESCE(transaction_id,''),COALESCE(refund_id,'')
           FROM credit_orders WHERE project_id=$1 AND id=$2 FOR UPDATE`, project, n.OrderID).Scan(append(o.columns(), &transaction, &refund)...)
		if err != nil {
			return err
		}
		if o.Provider != n.Provider || o.AmountMinor != n.AmountMinor || o.Currency != n.Currency ||
			(transaction != "" && transaction != n.TransactionID) {
			return problem(409, "Payment does not match order")
		}
		if n.RefundID != "" && (o.State == "pending" || (refund != "" && refund != n.RefundID)) {
			return problem(409, "Refund requires reconciliation")
		}
		res, err := c.ExecContext(ctx, `INSERT INTO credit_receipts(provider,event_id,project_id,order_id,transaction_id,refund_id)
            VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (provider,event_id) DO NOTHING`, n.Provider, n.EventID, project, n.OrderID, n.TransactionID, n.RefundID)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			var match bool
			err = c.QueryRowContext(ctx, `SELECT project_id=$3 AND order_id=$4 AND transaction_id=$5 AND refund_id=$6
                FROM credit_receipts WHERE provider=$1 AND event_id=$2`, n.Provider, n.EventID, project, n.OrderID, n.TransactionID, n.RefundID).Scan(&match)
			if err != nil {
				return err
			}
			if !match {
				return problem(409, "Payment event key already used")
			}
			return nil
		}
		if n.RefundID != "" {
			if o.State == "refunded" {
				return nil
			}
			_, err = c.ExecContext(ctx, `UPDATE credit_orders SET state='refunded',refund_id=$3 WHERE project_id=$1 AND id=$2`, project, o.ID, n.RefundID)
			if err != nil {
				return err
			}
			return c.record(ctx, "refund", o.ID, "", -o.Credits, 0)
		}
		if o.State != "pending" {
			return nil
		}
		_, err = c.ExecContext(ctx, `UPDATE credit_orders SET state='paid',transaction_id=$3 WHERE project_id=$1 AND id=$2`, project, o.ID, n.TransactionID)
		if err != nil {
			return err
		}
		return c.record(ctx, "purchase", o.ID, "", o.Credits, 0)
	})
}

// Only a billable service may call these functions, using its own quote and
// operation reference. A repeated reservation never grants new work.
func (a *App) reserveCredits(ctx context.Context, s Scope, ref, feature, rate string, units int64) (bool, error) {
	if !creditKey(ref) || !creditKey(feature) || !creditKey(rate) || units <= 0 || units > maxCreditValue {
		return false, problem(400, "Invalid hold")
	}
	created := false
	err := a.withCreditLock(ctx, s.Project, func(c *creditTx) error {
		if err := c.member(ctx, s.User, false); err != nil {
			return err
		}
		var match bool
		err := c.QueryRowContext(ctx, `SELECT reserved=$3 AND feature=$4 AND user_id=$5 AND rate_version=$6 FROM credit_holds
            WHERE project_id=$1 AND ref=$2`, s.Project, ref, units, feature, s.User, rate).Scan(&match)
		if err == nil {
			if !match {
				return problem(409, "Hold key already used")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if units > c.Balance {
			return problem(409, "Insufficient project credits")
		}
		_, err = c.ExecContext(ctx, `INSERT INTO credit_holds(project_id,ref,user_id,feature,rate_version,reserved)
            VALUES($1,$2,$3,$4,$5,$6)`, s.Project, ref, s.User, feature, rate, units)
		if err != nil {
			return err
		}
		created = true
		return c.record(ctx, "hold", "", ref, -units, units)
	})
	return created && err == nil, err
}

// Pass zero for a confirmed cancellation. Leave unknown outcomes on hold.
func (a *App) settleCredits(ctx context.Context, project, ref string, actual int64) error {
	return a.withCreditLock(ctx, project, func(c *creditTx) error { return c.settle(ctx, ref, actual) })
}

func (c *creditTx) settle(ctx context.Context, ref string, actual int64) error {
	if actual < 0 {
		return problem(400, "Negative charge")
	}
	var reserved int64
	var charged sql.NullInt64
	err := c.QueryRowContext(ctx, `SELECT reserved,charged FROM credit_holds WHERE project_id=$1 AND ref=$2`, c.project, ref).Scan(&reserved, &charged)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(404, "Unknown credit hold")
	}
	if err != nil {
		return err
	}
	if charged.Valid {
		if charged.Int64 != actual {
			return problem(409, "Hold already finalized")
		}
		return nil
	}
	if actual > reserved {
		return problem(409, "Charge exceeds hold")
	}
	_, err = c.ExecContext(ctx, `UPDATE credit_holds SET charged=$3,finished_at=clock_timestamp() WHERE project_id=$1 AND ref=$2`, c.project, ref, actual)
	if err != nil {
		return err
	}
	kind := "settle"
	if actual == 0 {
		kind = "release"
	}
	return c.record(ctx, kind, "", ref, reserved-actual, -reserved)
}
