package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func serviceTester(t *testing.T, a *App, s Scope) apiTester {
	t.Helper()
	m := http.NewServeMux()
	a.serviceRoutes(m)
	server := httptest.NewServer(m)
	t.Cleanup(server.Close)
	c := newAPITester(t, server.URL)
	u, err := url.Parse(server.URL)
	chatMust(t, err)
	token := newID() + newID()
	_, err = a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(token), s.User)
	chatMust(t, err)
	c.client.Jar.SetCookies(u, []*http.Cookie{{Name: "desk_session", Value: token}})
	return c
}

func TestServiceOrderFiltersPaymentsAndExport(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	owner, agent := serviceTester(t, a, s), serviceTester(t, a, other)
	root := "/api/projects/" + s.Project + "/orders"
	run := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	run("UPDATE projects SET timezone='Asia/Shanghai' WHERE id=$1", s.Project)
	run("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	run("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'c','Alice')", s.Project)
	run("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','c')", s.Project)
	run(`INSERT INTO materials(project_id,id,creator,name,filename,kind,format,size,version,payload)
 VALUES ($1,'photo',$2,'Blue','blue.png','image','png',1,1,'x'),
 ($1,'incomplete',$2,'Draft','blue.png','image','png',1,0,''),
 ($1,'doc',$2,'Text','blue.txt','file','txt',1,1,'x'),
 ($3,'foreign',$4,'Private','blue.png','image','png',1,1,'x')`, s.Project, s.User, other.Project, other.User)
	order := result{"request_id": "a", "conversation_id": "thread", "title": "Shoes", "note": "Large", "external_ref": "S-278", "platform": "Shop", "currency": "USD", "amount_minor": 1900}
	for _, id := range []string{"incomplete", "doc", "foreign"} {
		order["image_id"] = id
		owner.request("POST", root, order, nil, 404)
	}
	order["image_id"] = "photo"
	var row struct{ ID string }
	owner.request("POST", root, order, &row, 200)
	order["image_id"] = ""
	owner.request("POST", root, order, nil, 409)
	order["request_id"] = "b"
	order["external_ref"] = "S-279"
	owner.request("POST", root, order, nil, 200)
	path := root + "/" + row.ID
	run("UPDATE crm_items SET created_at='2026-05-01 16:00:00+00' WHERE project_id=$1 AND id=$2", s.Project, row.ID)
	for _, n := range []int{0, -1, 1901} {
		owner.request("PATCH", path, result{"version": 1, "status": "paid", "paid_minor": n}, nil, 400)
	}
	owner.request("PATCH", path, result{"version": 1, "status": "paid", "paid_minor": 1750}, nil, 200)
	owner.request("PATCH", path, result{"version": 2, "status": "paid", "paid_minor": 1700, "detail": "oops"}, nil, 400)
	var page struct {
		Items []crmDTO
		Total int
	}
	query := "?number=278&customer=ali&title=HOE&status=paid&platform=shop&start=2026-05-02&end=2026-05-02"
	owner.request("GET", root+"/search"+query, nil, &page, 200)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != row.ID || page.Items[0].Paid != 1750 || page.Items[0].ImageName != "Blue" || page.Items[0].Image != "photo" {
		t.Fatalf("payment or image mismatch %+v", page)
	}
	for _, q := range []string{"page=0", "start=2026-02-30", "start=2026-05-01&end=2026-04-30", "status=closed"} {
		owner.request("GET", root+"/search?"+q, nil, nil, 400)
	}
	for _, q := range []string{"number=missing", "customer=zzz", "title=%25", "platform=amazon", "status=cancelled", "number=278&end=2026-05-01", "number=278&start=2026-05-03"} {
		owner.request("GET", root+"/search?"+q, nil, &page, 200)
		if page.Total != 0 {
			t.Fatal("unexpected matched order", q)
		}
	}
	filter := result{"number": "278", "status": "paid"}
	var exported []crmDTO
	agent.request("GET", root+"/search", nil, nil, 403)
	run("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", s.Project, other.User)
	agent.request("GET", root+"/search", nil, nil, 200)
	agent.request("POST", root+"/export", filter, nil, 403)
	agent.request("GET", root+"/conversions", nil, nil, 403)
	agent.request("PUT", root+"/conversions", result{}, nil, 403)
	run("INSERT INTO project_roles(project_id,id,name,export_contacts) VALUES($1,'r','Sales',true)", s.Project)
	run("INSERT INTO project_role_assignments(project_id,user_id,role_id) VALUES($1,$2,'r')", s.Project, other.User)
	agent.request("POST", root+"/export", filter, &exported, 200)
	if len(exported) != 1 || exported[0].Paid != 1750 || exported[0].External != "S-278" || exported[0].Note != "Large" {
		t.Fatal(exported)
	}
	run("UPDATE project_roles SET export_contacts=false,export_sessions=true WHERE project_id=$1", s.Project)
	agent.request("POST", root+"/export", filter, nil, 403)
	owner.request("PATCH", path, result{"version": 2, "status": "refunded"}, nil, 200)
	run("DELETE FROM materials WHERE project_id=$1 AND id='photo'", s.Project)
	owner.request("GET", root+"/search?status=refunded", nil, &page, 200)
	if len(page.Items) != 1 || page.Items[0].Paid != 1750 || page.Items[0].Image != "" {
		t.Fatal("refund or material removal", page)
	}
}

func TestServiceConversionGrants(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	owner := serviceTester(t, a, s)
	root := "/api/projects/" + s.Project + "/orders"
	settings := root + "/conversions"
	run := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	run(`INSERT INTO open_clients(id,project_id,name,enabled,scopes,generation)
  VALUES ('local',$1,'Store',true,'{events}','x'),('other',$2,'Private',true,'{events}','x'),('noevents',$1,'Unreadable',true,'{contacts}','x')`, s.Project, other.Project)
	run(`INSERT INTO open_hooks VALUES
 ('local','A','https://shop.example.com/a',true,'{}'),
 ('local','B','https://shop.example.com/b',true,'{}'),
 ('local','C','https://shop.example.com/c',false,'{}'),
 ('other','A','https://shop.example.com/a',true,'{}'),
 ('noevents','A','https://shop.example.com/a',true,'{}')`)
	var targets []struct {
		Label            string
		Authorized       bool
		Version, Matched int
	}
	owner.request("GET", settings, nil, &targets, 200)
	if len(targets) != 2 || targets[0].Authorized || targets[1].Authorized {
		t.Fatal(targets)
	}
	grant := result{"client_id": "local", "client_version": 1, "label": "A", "destination": "https://shop.example.com/a", "version": 0}
	owner.request("PUT", settings, grant, nil, 400)
	grant["authorized"] = true
	for _, id := range []string{"other", "noevents"} {
		grant["client_id"] = id
		owner.request("PUT", settings, grant, nil, 409)
	}
	grant["client_id"] = "local"
	for _, dest := range []string{"http://shop.example.com/a", "https://127.0.0.1/a", "https://shop.example.com/a?token=x"} {
		grant["destination"] = dest
		owner.request("PUT", settings, grant, nil, 400)
	}
	grant["destination"] = "https://shop.example.com/b"
	owner.request("PUT", settings, grant, nil, 409)
	grant["destination"] = "https://shop.example.com/a"
	owner.request("PUT", settings, grant, &targets, 200)
	if len(targets) != 2 || !targets[0].Authorized || targets[0].Version != 1 || targets[1].Authorized {
		t.Fatal(targets)
	}
	owner.request("PUT", settings, grant, nil, 409)
	run("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'c','Alice')", s.Project)
	run("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','c')", s.Project)
	var row struct{ ID string }
	owner.request("POST", root, result{"request_id": "a", "conversation_id": "thread", "title": "Shoes", "currency": "USD", "amount_minor": 1900}, &row, 200)
	owner.request("PATCH", root+"/"+row.ID, result{"version": 1, "status": "paid"}, nil, 200)
	owner.request("PATCH", root+"/"+row.ID, result{"version": 2, "status": "paid", "detail": "still paid"}, nil, 200)
	owner.request("GET", settings, nil, &targets, 200)
	if targets[0].Matched != 1 || targets[1].Matched != 0 {
		t.Fatal(targets)
	}
	var count int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM open_deliveries").Scan(&count))
	if count != 0 {
		t.Fatal("unexpected external delivery")
	}
	grant["authorized"] = false
	grant["version"] = 1
	owner.request("PUT", settings, grant, &targets, 200)
	if targets[0].Authorized || targets[0].Matched != 0 {
		t.Fatal("grant was not revoked")
	}
	grant["authorized"] = true
	grant["version"] = 2
	owner.request("PUT", settings, grant, &targets, 200)
	if targets[0].Matched != 0 || !targets[0].Authorized {
		t.Fatal("retroactive authorization")
	}
	run("UPDATE open_clients SET version=version+1 WHERE id='local'")
	owner.request("GET", settings, nil, &targets, 200)
	if targets[0].Authorized {
		t.Fatal("old consent survived credential rotation")
	}
	grant["version"] = 3
	owner.request("PUT", settings, grant, nil, 409)
}

func TestServiceTicketSearchAndSummary(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	c := serviceTester(t, a, s)
	root := "/api/projects/" + s.Project + "/tickets"
	_, err := a.db.Exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'c','Alice')", s.Project)
	chatMust(t, err)
	_, err = a.db.Exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','c')", s.Project)
	chatMust(t, err)
	_, err = a.db.Exec(`WITH rows AS (
  INSERT INTO crm_items(project_id,kind,id,request_id,conversation_id,created_by,title,created_at)
  SELECT $1,'tickets','case-'||x,'r'||x,'thread',$2,'Delivery',now()-interval '3 days'
  FROM generate_series(1,21) x RETURNING *
 )
 INSERT INTO crm_updates(project_id,kind,item_id,version,actor,status,detail)
 SELECT project_id,kind,id,version,created_by,status,'Waiting' FROM rows`, s.Project, s.User)
	chatMust(t, err)
	var row struct{ ID string }
	c.request("POST", root, result{"request_id": "new", "conversation_id": "thread", "title": "Broken", "note": "Parcel"}, &row, 200)
	c.request("PATCH", root+"/"+row.ID, result{"version": 1, "status": "processing", "detail": "Investigation"}, nil, 200)
	var page struct {
		Items   []crmDTO
		Total   int
		Summary map[string]int
	}
	for _, q := range []string{"parcel", "brok", "INVEST", row.ID[:10]} {
		c.request("GET", root+"/search?status=processing&q="+q, nil, &page, 200)
		if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != row.ID || page.Summary["pending"] != 21 || page.Summary["processing"] != 1 || page.Summary["today"] != 1 {
			t.Fatal(page)
		}
	}
	c.request("GET", root+"/search?status=pending&page=2", nil, &page, 200)
	if page.Total != 21 || len(page.Items) != 1 || page.Items[0].Status != "pending" {
		t.Fatal("incorrect paging", page)
	}
	c.request("GET", root+"/search?status=paid", nil, nil, 400)
}
