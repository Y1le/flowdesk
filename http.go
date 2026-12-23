package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type App struct {
	campaignProvider campaignProvider
	db               *sql.DB
	cache            *redis.Client
	payments         paymentAdapter
	adapters         serviceAdapters
	sandbox          bool
}
type Scope struct{ Project, User, Role string }
type result map[string]any
type requestError struct {
	Status  int
	Message string
}

func (e *requestError) Error() string    { return e.Message }
func problem(code int, msg string) error { return &requestError{code, msg} }
func decode(r *http.Request, dst any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		return problem(400, "Invalid request")
	}
	return nil
}
func respond(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		var p *requestError
		if !errors.As(err, &p) {
			log.Printf("request failed (%T)", err)
			p = &requestError{500, "Internal error"}
		}
		w.WriteHeader(p.Status)
		v = result{"error": p.Message}
	}
	if v == nil {
		v = result{"ok": true}
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print("encoding failed")
	}
}
func (a *App) public(m *http.ServeMux, pattern string, fn func(*http.Request) (any, error)) {
	m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { v, e := fn(r); respond(w, v, e) })
}
func (a *App) user(r *http.Request) (string, error) {
	cookie, e := r.Cookie("desk_session")
	if e != nil || len(cookie.Value) != 64 {
		return "", problem(401, "Sign in required")
	}
	var uid string
	e = a.db.QueryRowContext(r.Context(), "SELECT user_id FROM auth_sessions WHERE digest=$1 AND expires_at>now()", sum(cookie.Value)).Scan(&uid)
	if e == sql.ErrNoRows {
		return "", problem(401, "Sign in required")
	}
	return uid, e
}
func (a *App) scope(r *http.Request) (Scope, error) {
	s := Scope{Project: r.PathValue("project")}
	var e error
	s.User, e = a.user(r)
	if e != nil {
		return s, e
	}
	e = a.db.QueryRowContext(r.Context(), "SELECT role FROM members WHERE project_id=$1 AND user_id=$2", s.Project, s.User).Scan(&s.Role)
	if e == sql.ErrNoRows {
		return s, problem(403, "Project access denied")
	}
	return s, e
}
func requiresWebsite(pattern string) bool {
	_, tail, ok := strings.Cut(pattern, "/api/projects/{project}/")
	if !ok {
		return false
	}
	part, _, _ := strings.Cut(tail, "/")
	switch part {
	case "conversations", "contacts", "sessions", "schedule", "quality", "tags", "lifecycle", "reports", "orders", "tickets", "binding-targets", "views":
		return true
	}
	return false
}

func (a *App) checkWebsite(r *http.Request, s Scope) error {
	if s.Role == "owner" {
		return nil
	}
	var allowed bool
	if err := a.db.QueryRowContext(r.Context(), "SELECT website_access($1,$2)", s.Project, s.User).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return problem(403, "Website access required")
	}
	return nil
}

func (a *App) project(m *http.ServeMux, pattern string, fn func(*http.Request, Scope) (any, error)) {
	a.public(m, pattern, func(r *http.Request) (any, error) {
		s, e := a.scope(r)
		if e != nil {
			return nil, e
		}
		if requiresWebsite(pattern) {
			if e = a.checkWebsite(r, s); e != nil {
				return nil, e
			}
		}
		return fn(r, s)
	})
}
func (a *App) handler(static http.Handler) http.Handler {
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.chatRoutes(m)
	a.billingRoutes(m)
	a.serviceRoutes(m)
	a.replyRoutes(m)
	a.automationRoutes(m)
	a.campaignRoutes(m)
	a.operations(m)
	a.hostedAccountRoutes(m, a.adapters.accounts...)
	a.channelBotRoutes(m)
	a.proxyRoutes(m)
	a.sitePluginRoutes(m)
	a.customerListRoutes(m)
	a.hostingReportRoutes(m)
	a.hostingRoutes(m)
	a.whatsAppRoutes(m)
	a.aiToolsRoutes(m)
	a.botRoutes(m)
	a.appStoreRoutes(m)
	a.businessAPIRoutes(m)
	a.openPlatformRoutes(m)
	a.archiveRoutes(m)
	a.referralRoutes(m)
	a.diversionRoutes(m)
	a.friendImportRoutes(m)
	a.smsRoutes(m)
	a.socialReportRoutes(m)
	a.roleRoutes(m)
	a.bindingRoutes(m)
	a.issueRoutes(m)
	a.socialRoutes(m)
	a.alertRoutes(m)
	a.efficiencyRoutes(m)
	a.digestRoutes(m)
	a.sessionAnalysisRoutes(m)
	a.analysisAIRoutes(m)
	a.messageTemplateRoutes(m)
	a.busyRoutes(m)
	a.materialRoutes(m)
	a.funnelRoutes(m)
	a.bigTableRoutes(m)
	a.riskRoutes(m)
	a.viewRoutes(m)
	a.stageAIRoutes(m)
	a.dashboardRoutes(m)
	a.qualityRoutes(m)
	a.aiStaffRoutes(m)
	a.lifecycleRoutes(m)
	a.customerReportRoutes(m)
	a.knowledgeRoutes(m)
	a.fieldRoutes(m)
	a.serviceReportRoutes(m)
	a.onlineRoutes(m)
	a.aiRoutes(m)
	a.broadcastTemplateRoutes(m)
	a.shiftRoutes(m)
	a.loginLogRoutes(m)
	a.scheduleRoutes(m)
	a.sessionRoutes(m)
	a.tagRoutes(m)
	m.HandleFunc("GET /api/projects/{project}/events", a.socket)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { respond(w, nil, problem(404, "API not found")) })
	if static != nil {
		m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			static.ServeHTTP(w, r)
		})
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !strings.HasPrefix(r.URL.Path, "/widget/") {
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") || (r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events")) {
			m.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if r.Method != "GET" && r.Method != "HEAD" && r.ContentLength != 0 && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			respond(w, nil, problem(415, "JSON required"))
			return
		}
		m.ServeHTTP(w, r.WithContext(ctx))
	})
	return http.NewCrossOriginProtection().Handler(handler)
}
