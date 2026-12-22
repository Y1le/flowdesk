package main

import (
	"database/sql"
	"net/url"
	"os"
	"testing"
)

func testApp(t *testing.T) *App {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid database URL")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "desk_test_" + newID()
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer admin.Close()
		if _, e := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); e != nil {
			t.Error(e)
		}
	})
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := connect(u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &App{db: db}
}
func testProject(t *testing.T, a *App) Scope {
	t.Helper()
	s := Scope{newID(), newID(), "owner"}
	tenant := newID()
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	must("INSERT INTO tenants VALUES ($1,'Test')", tenant)
	must("INSERT INTO users(id,name,email) VALUES($1,'Owner',$2)", s.User, s.User+"@example.invalid")
	must("INSERT INTO projects(id,tenant_id,name,widget_key) VALUES ($1,$2,'Test',$3)", s.Project, tenant, newID())
	must("INSERT INTO members VALUES ($1,$2,'owner')", s.Project, s.User)
	return s
}
