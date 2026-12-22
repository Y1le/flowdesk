package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func checkCreditErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expectCreditState(t *testing.T, a *App, s Scope, balance, held int64, total int) {
	t.Helper()
	got, err := a.billingSummary(httptest.NewRequest("GET", "/", nil), s)
	checkCreditErr(t, err)
	info := got.(billingInfo)
	var avail, reserved int64
	var entries int
	checkCreditErr(t, a.db.QueryRow(`SELECT COALESCE(SUM(delta),0),COALESCE(SUM(held_delta),0),COUNT(*)
        FROM credit_ledger WHERE project_id=$1`, s.Project).Scan(&avail, &reserved, &entries))
	if info.Balance != balance || info.Held != held || avail != balance || reserved != held || entries != total {
		t.Fatalf("project %s, info=%+v ledger=(%d,%d,%d), want (%d,%d,%d)", s.Project, info, avail, reserved, entries, balance, held, total)
	}
}

// Fixture prices and the test-only provider never appear in production code.
func fixtureCreditOrder(t *testing.T, a *App, s Scope, request string) verifiedPayment {
	t.Helper()
	item := creditProduct{"sample", "USD", 950, 100}
	order, err := a.pendingCreditOrder(t.Context(), s, request, "fixture", item)
	checkCreditErr(t, err)
	same, err := a.pendingCreditOrder(t.Context(), s, request, "fixture", item)
	checkCreditErr(t, err)
	if order.ID != same.ID {
		t.Fatal("duplicate order")
	}
	item.Credits++
	if _, err = a.pendingCreditOrder(t.Context(), s, request, "fixture", item); err == nil {
		t.Fatal("reused order id with different price")
	}
	return verifiedPayment{Provider: "fixture", OrderID: order.ID, EventID: newID(), TransactionID: newID(), Currency: order.Currency, AmountMinor: order.AmountMinor}
}

func TestBillingIsolationAndDoubleDelivery(t *testing.T) {
	a := testApp(t)
	one := testProject(t, a)
	two := Scope{Project: newID(), User: one.User, Role: "owner"}
	_, err := a.db.Exec(`INSERT INTO projects(id,tenant_id,name,widget_key) SELECT $1,tenant_id,'Second',$2 FROM projects WHERE id=$3`, two.Project, newID(), one.Project)
	checkCreditErr(t, err)
	_, err = a.db.Exec(`INSERT INTO members(project_id,user_id,role) VALUES ($1,$2,'owner')`, two.Project, two.User)
	checkCreditErr(t, err)
	ctx := t.Context()
	expectCreditState(t, a, one, 0, 0, 0)
	payment := fixtureCreditOrder(t, a, one, "request")
	other := fixtureCreditOrder(t, a, two, "request")
	expectCreditState(t, a, one, 0, 0, 0)
	bad := payment
	bad.Currency = "CNY"
	if a.applyVerifiedPayment(ctx, bad) == nil {
		t.Fatal("wrong currency")
	}
	bad = payment
	bad.AmountMinor++
	if a.applyVerifiedPayment(ctx, bad) == nil {
		t.Fatal("wrong amount")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := a.applyVerifiedPayment(ctx, payment); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	replay := payment
	replay.EventID = newID()
	checkCreditErr(t, a.applyVerifiedPayment(ctx, replay))
	wrong := other
	wrong.EventID = payment.EventID
	if a.applyVerifiedPayment(ctx, wrong) == nil {
		t.Fatal("event shared between projects")
	}
	wrong = other
	wrong.TransactionID = payment.TransactionID
	if a.applyVerifiedPayment(ctx, wrong) == nil {
		t.Fatal("transaction shared between projects")
	}
	expectCreditState(t, a, one, 100, 0, 1)
	expectCreditState(t, a, two, 0, 0, 0)
	if _, err := a.reserveCredits(ctx, two, "request", "translation", "v1", 1); err == nil {
		t.Fatal("spent another project's balance")
	}
	checkCreditErr(t, a.applyVerifiedPayment(ctx, other))
	expectCreditState(t, a, two, 100, 0, 1)
	refund := payment
	refund.RefundID = newID()
	refund.EventID = newID()
	checkCreditErr(t, a.applyVerifiedPayment(ctx, refund))
	checkCreditErr(t, a.applyVerifiedPayment(ctx, refund))
	checkCreditErr(t, a.applyVerifiedPayment(ctx, payment))
	expectCreditState(t, a, one, 0, 0, 2)
	expectCreditState(t, a, two, 100, 0, 1)
	out, err := a.billingOrders(httptest.NewRequest("GET", "/", nil), two)
	checkCreditErr(t, err)
	page := out.(billingPage[creditOrder])
	if len(page.Items) != 1 || page.Items[0].ID != other.OrderID || page.Items[0].State != "paid" {
		t.Fatal(page)
	}
}

func TestBillingConcurrentHolds(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	ctx := t.Context()
	payment := fixtureCreditOrder(t, a, s, "purchase")
	checkCreditErr(t, a.applyVerifiedPayment(ctx, payment))
	result := make(chan string, 2)
	for _, ref := range []string{"one", "two"} {
		go func() {
			ok, err := a.reserveCredits(ctx, s, ref, "translate", "v1", 70)
			if ok && err == nil {
				result <- ref
				return
			}
			var p *requestError
			if !errors.As(err, &p) || p.Status != 409 {
				t.Errorf("unexpected hold failure %v", err)
			}
			result <- ""
		}()
	}
	x, y := <-result, <-result
	if (x == "") == (y == "") {
		t.Fatal("expected one successful hold")
	}
	winner := x + y
	expectCreditState(t, a, s, 30, 70, 2)
	ok, err := a.reserveCredits(ctx, s, winner, "translate", "v1", 70)
	checkCreditErr(t, err)
	if ok {
		t.Fatal("replayed hold created work")
	}
	if _, err = a.reserveCredits(ctx, s, winner, "translate", "v1", 71); err == nil {
		t.Fatal("conflicting hold")
	}
	if a.settleCredits(ctx, s.Project, winner, 71) == nil {
		t.Fatal("overcharge")
	}
	checkCreditErr(t, a.settleCredits(ctx, s.Project, winner, 48))
	checkCreditErr(t, a.settleCredits(ctx, s.Project, winner, 48))
	if a.settleCredits(ctx, s.Project, winner, 0) == nil {
		t.Fatal("settled hold released")
	}
	expectCreditState(t, a, s, 52, 0, 3)
	payment.RefundID = newID()
	payment.EventID = newID()
	if a.applyVerifiedPayment(ctx, payment) == nil {
		t.Fatal("refund created negative balance")
	}
	expectCreditState(t, a, s, 52, 0, 3)
	for i := range 12 {
		key := fmt.Sprint(i)
		_, err := a.reserveCredits(ctx, s, key, "translate", "v1", 52)
		checkCreditErr(t, err)
		checkCreditErr(t, a.settleCredits(ctx, s.Project, key, 0))
		checkCreditErr(t, a.settleCredits(ctx, s.Project, key, 0))
	}
	expectCreditState(t, a, s, 52, 0, 27)
	page1, err := a.billingLedger(httptest.NewRequest("GET", "/", nil), s)
	checkCreditErr(t, err)
	data := page1.(billingPage[creditLine])
	if len(data.Items) != 25 || data.Items[0].Kind != "release" || data.Items[24].Kind != "settle" || data.Items[24].Delta != 22 {
		t.Fatal("ledger first page")
	}
	page2, err := a.billingLedger(httptest.NewRequest("GET", "/?before="+data.Next, nil), s)
	checkCreditErr(t, err)
	tail := page2.(billingPage[creditLine])
	if len(tail.Items) != 2 || tail.Next != "" || tail.Items[1].Kind != "purchase" {
		t.Fatal("ledger tail")
	}
}

type testCreditProvider struct{}

func (testCreditProvider) Provider() string { return "test" }
func (testCreditProvider) Catalog(context.Context, string) ([]creditProduct, error) {
	return []creditProduct{{"fixture", "EUR", 18, 2}}, nil
}
func (testCreditProvider) CheckoutURL(_ context.Context, o creditOrder) (string, error) {
	return "https://payments.invalid/" + o.ID, nil
}
func (testCreditProvider) Verify(context.Context, http.Header, []byte) (verifiedPayment, error) {
	return verifiedPayment{}, errors.New("no provider")
}
func TestBillingPrivateRoutes(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	session := newID() + newID()
	_, err := a.db.Exec(`INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES ($1,$2,now()+interval '1 hour')`, sum(session), s.User)
	checkCreditErr(t, err)
	m := http.NewServeMux()
	a.billingRoutes(m)
	expect := func(path, body string, want int) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/projects/"+s.Project+"/billing"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: session})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s expected %d got %d %s", path, want, w.Code, w.Body.String())
		}
	}
	payload := `{"product_id":"fixture","request_id":"op"}`
	expect("/orders", payload, 503)
	expect("/catalog", "", 503)
	expect("/orders", `{"product_id":"test","request_id":"op","credits":10}`, 400)
	a.payments = testCreditProvider{}
	expect("/orders", payload, 200)
	expect("/orders", payload, 200)
	expectCreditState(t, a, s, 0, 0, 0)
	expect("/orders?before=-1", "", 400)
	_, err = a.db.Exec(`UPDATE members SET role='agent' WHERE project_id=$1`, s.Project)
	checkCreditErr(t, err)
	expect("", "", 200)
	expect("/ledger", "", 403)
	expect("/orders", "", 403)
	expect("/orders", payload, 403)
	expect("/catalog", "", 403)
	s.Project = testProject(t, a).Project
	expect("", "", 403)
}
