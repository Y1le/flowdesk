package main

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (a *App) billingRoutes(m *http.ServeMux) {
	a.project(m, "GET /api/projects/{project}/billing", a.billingSummary)
	a.project(m, "GET /api/projects/{project}/billing/catalog", a.billingCatalog)
	a.project(m, "GET /api/projects/{project}/billing/ledger", a.billingLedger)
	a.project(m, "GET /api/projects/{project}/billing/orders", a.billingOrders)
	a.project(m, "POST /api/projects/{project}/billing/orders", a.newCreditOrder)
}

func requireBillingOwner(s Scope) error {
	if s.Role != "owner" {
		return problem(403, "Project owner required")
	}
	return nil
}

type billingInfo struct {
	creditAccount
	CanManage       bool `json:"can_manage"`
	PaymentsEnabled bool `json:"payments_enabled"`
}

func (a *App) billingSummary(r *http.Request, s Scope) (any, error) {
	info := billingInfo{CanManage: s.Role == "owner", PaymentsEnabled: a.payments != nil}
	err := a.db.QueryRowContext(r.Context(), `SELECT COALESCE(a.balance,0),COALESCE(a.held,0)
        FROM projects p LEFT JOIN credit_accounts a ON a.project_id=p.id WHERE p.id=$1`, s.Project).Scan(&info.Balance, &info.Held)
	return info, err
}

func (a *App) creditCatalog(ctx context.Context, project string) ([]creditProduct, error) {
	if a.payments == nil {
		return nil, problem(503, "Payments are not configured")
	}
	products, err := a.payments.Catalog(ctx, project)
	if err != nil {
		return nil, problem(503, "Credit catalog unavailable")
	}
	seen := map[string]bool{}
	for _, p := range products {
		if !p.valid() || seen[p.ProductID] {
			return nil, problem(503, "Invalid credit catalog")
		}
		seen[p.ProductID] = true
	}
	if products == nil {
		products = []creditProduct{}
	}
	return products, nil
}

func (a *App) billingCatalog(r *http.Request, s Scope) (any, error) {
	if err := requireBillingOwner(s); err != nil {
		return nil, err
	}
	return a.creditCatalog(r.Context(), s.Project)
}

func (a *App) newCreditOrder(r *http.Request, s Scope) (any, error) {
	if err := requireBillingOwner(s); err != nil {
		return nil, err
	}
	var data struct {
		Request string `json:"request_id"`
		Product string `json:"product_id"`
	}
	if err := decode(r, &data); err != nil {
		return nil, err
	}
	if !creditKey(data.Request) || !creditKey(data.Product) {
		return nil, problem(400, "Invalid order request")
	}
	products, err := a.creditCatalog(r.Context(), s.Project)
	if err != nil {
		return nil, err
	}
	for _, item := range products {
		if item.ProductID != data.Product {
			continue
		}
		o, err := a.pendingCreditOrder(r.Context(), s, data.Request, a.payments.Provider(), item)
		if err != nil {
			return nil, err
		}
		if o.State != "pending" {
			return map[string]any{"order": o}, nil
		}
		link, err := a.payments.CheckoutURL(r.Context(), o)
		if err != nil {
			return nil, problem(503, "Checkout unavailable; retry the same request")
		}
		dest, err := url.Parse(link)
		if err != nil || dest.Scheme != "https" || dest.Hostname() == "" || dest.User != nil {
			return nil, problem(503, "Invalid checkout URL")
		}
		return map[string]any{"order": o, "checkout_url": link}, nil
	}
	return nil, problem(409, "Product unavailable")
}

const billingPageSize = 25

func billingCursor(r *http.Request, s Scope) (int64, error) {
	if err := requireBillingOwner(s); err != nil {
		return 0, err
	}
	val := r.URL.Query().Get("before")
	if val == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(val, 10, 64)
	if err != nil || n <= 0 {
		return 0, problem(400, "Invalid cursor")
	}
	return n, nil
}

type billingPage[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

func (a *App) billingOrders(r *http.Request, s Scope) (any, error) {
	before, err := billingCursor(r, s)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT seq,`+creditOrderCols+` FROM credit_orders
       WHERE project_id=$1 AND ($2::bigint=0 OR seq<$2) ORDER BY seq DESC LIMIT $3`, s.Project, before, billingPageSize+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := billingPage[creditOrder]{Items: []creditOrder{}}
	var seq int64
	for rows.Next() {
		if len(out.Items) == billingPageSize {
			out.Next = strconv.FormatInt(seq, 10)
			break
		}
		var item creditOrder
		if err := rows.Scan(append([]any{&seq}, item.columns()...)...); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

type creditLine struct {
	creditAccount
	Kind        string    `json:"kind"`
	Ref         string    `json:"ref"`
	Feature     string    `json:"feature"`
	RateVersion string    `json:"rate_version"`
	Delta       int64     `json:"delta"`
	HeldDelta   int64     `json:"held_delta"`
	Created     time.Time `json:"created_at"`
}

func (a *App) billingLedger(r *http.Request, s Scope) (any, error) {
	before, err := billingCursor(r, s)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT l.seq,l.kind,COALESCE(l.order_id,l.hold_ref),
        COALESCE(h.feature,''),COALESCE(h.rate_version,''),l.delta,l.held_delta,l.balance,l.held,l.created_at
        FROM credit_ledger l LEFT JOIN credit_holds h ON h.project_id=l.project_id AND h.ref=l.hold_ref
        WHERE l.project_id=$1 AND ($2::bigint=0 OR l.seq<$2) ORDER BY l.seq DESC LIMIT $3`, s.Project, before, billingPageSize+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := billingPage[creditLine]{Items: []creditLine{}}
	var seq int64
	for rows.Next() {
		if len(out.Items) == billingPageSize {
			out.Next = strconv.FormatInt(seq, 10)
			break
		}
		var l creditLine
		err = rows.Scan(&seq, &l.Kind, &l.Ref, &l.Feature, &l.RateVersion, &l.Delta, &l.HeldDelta, &l.Balance, &l.Held, &l.Created)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, l)
	}
	return out, rows.Err()
}
