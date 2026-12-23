package main

import (
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"unicode"
)

type proxyService struct {
	hostedAccounts
	key      cipher.AEAD
	provider ProxyProvider
	name     string
}

type ProxyAddress struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
}

type proxyForm struct {
	ProxyAddress
	Password *string `json:"password"`
	Remark   string  `json:"remark"`
}

type proxyVersion struct {
	Version int `json:"version"`
}

func (a *App) proxyRoutes(m *http.ServeMux) {
	p := &proxyService{hostedAccounts: hostedAccounts{App: a}}
	if key, err := hex.DecodeString(os.Getenv("FLOWDESK_PROXY_KEY")); err == nil && len(key) == 32 {
		if block, err := aes.NewCipher(key); err == nil {
			p.key, _ = cipher.NewGCMWithRandomNonce(block)
		}
	}
	if adapter := a.adapters.proxy; adapter != nil && adapter.Authorization() == "authorized_third_party" {
		if name := adapter.Provider(); validProxyProvider.MatchString(name) {
			p.provider, p.name = adapter, name
		}
	}
	const root = "/api/projects/{project}/proxies"
	for path, fn := range map[string]func(*http.Request, Scope) (any, error){
		"GET " + root:                                 p.listProxies,
		"POST " + root:                                p.createProxy,
		"PUT " + root + "/{proxy}":                    p.editProxy,
		"DELETE " + root + "/{proxy}":                 p.deleteProxy,
		"POST " + root + "/{proxy}/detect":            p.detectProxy,
		"POST " + root + "/{proxy}/bind":              p.bindProxy,
		"POST " + root + "/match":                     p.matchProxy,
		"POST " + root + "/bindings/{binding}/unbind": p.manageBinding,
		"POST " + root + "/bindings/{binding}/query":  p.manageBinding,
	} {
		a.project(m, path, func(r *http.Request, s Scope) (any, error) {
			if s.Role != "owner" {
				return nil, problem(403, "Owner access required")
			}
			if !chatText(r.PathValue("proxy")+r.PathValue("binding"), 128) {
				return nil, problem(400, "Invalid proxy ID")
			}
			return fn(r, s)
		})
	}
}

func (p *proxyService) listProxies(r *http.Request, s Scope) (any, error) {
	var proxies, accounts, bindings json.RawMessage
	err := p.db.QueryRowContext(r.Context(), `WITH b AS (
 SELECT id,proxy_id,channel,account_id,status FROM proxy_bindings WHERE project_id=$1
), counts AS (
 SELECT proxy_id, count(*) total, count(*) FILTER (WHERE channel='whatsapp') whatsapp,
 count(*) FILTER (WHERE channel='telegram') telegram, count(*) FILTER (WHERE channel='line') line,
 count(*) FILTER (WHERE channel='tiktok') tiktok FROM b WHERE status<>'binding' GROUP BY proxy_id
), items AS (
 SELECT p.id,host,port,username,password_cipher IS NOT NULL has_password,remark,protocol,country,detected_at,created_at,version,
 coalesce(whatsapp,0) whatsapp,coalesce(telegram,0) telegram,coalesce(line,0) line,coalesce(tiktok,0) tiktok,coalesce(total,0) total
 FROM proxies p LEFT JOIN counts c ON c.proxy_id=p.id WHERE p.project_id=$1
), a AS (
 SELECT id,name,channel,status='active' AND secret_ref<>'' AND (expires_at IS NULL OR expires_at>now())
 AND NOT EXISTS(SELECT FROM b WHERE b.channel=c.channel AND b.account_id=c.id) eligible
 FROM channel_accounts c WHERE project_id=$1 AND channel IN ('whatsapp','line')
)
SELECT coalesce((SELECT json_agg(items ORDER BY created_at DESC,id) FROM items),'[]'),
 coalesce((SELECT json_agg(a ORDER BY channel,name,id) FROM a),'[]'),
 coalesce((SELECT json_agg(b ORDER BY channel,account_id) FROM b),'[]')
WHERE EXISTS (SELECT FROM members WHERE project_id=$1 AND user_id=$2 AND role='owner')`, s.Project, s.User).Scan(&proxies, &accounts, &bindings)
	if err == sql.ErrNoRows {
		return nil, problem(403, "Owner access required")
	}
	return result{"key_ready": p.key != nil, "provider": p.name, "proxies": proxies, "accounts": accounts, "bindings": bindings}, err
}

func proxyHost(raw string) string {
	h := strings.ToLower(strings.Trim(raw, " "))
	if ip, err := netip.ParseAddr(h); err == nil {
		if validPublicIP(ip) && ip.Zone() == "" {
			return ip.Unmap().String()
		}
		return ""
	}
	if strings.ContainsAny(h, "/?#:@%[]\\") || !publicEndpoint("https://"+h) {
		return ""
	}
	// Reject numeric and legacy integer IP spellings that URL clients may reinterpret.
	last := h[strings.LastIndexByte(h, '.')+1:]
	if last[0] < 'a' || last[0] > 'z' || strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".home.arpa") {
		return ""
	}
	return h
}

func (f *proxyForm) normalize() error {
	f.Host = proxyHost(f.Host)
	f.Username = strings.Trim(f.Username, " ")
	f.Remark = strings.TrimSpace(f.Remark)
	if f.Host == "" || f.Port < 1 || f.Port > 65535 || !chatText(f.Username, 256) || !chatText(f.Remark, 128) ||
		strings.IndexFunc(f.Username, unicode.IsControl) >= 0 ||
		f.Password != nil && (!chatText(*f.Password, 1024) || strings.IndexFunc(*f.Password, unicode.IsControl) >= 0) {
		return problem(400, "Invalid proxy configuration")
	}
	return nil
}

func (a ProxyAddress) keyScope(project, id string) []byte {
	return []byte("proxy-v1\x00" + project + "\x00" + id + "\x00" + a.Host + "\x00" + strconv.Itoa(a.Port) + "\x00" + a.Username)
}

func (p *proxyService) encrypt(project, id string, f proxyForm, current []byte) ([]byte, error) {
	if f.Password == nil {
		return current, nil
	}
	if *f.Password == "" {
		return nil, nil
	}
	if p.key == nil {
		return nil, problem(503, "Proxy encryption unavailable")
	}
	return p.key.Seal(nil, nil, []byte(*f.Password), f.keyScope(project, id)), nil
}

func (p *proxyService) insertProxy(tx *sql.Tx, s Scope, id string, f proxyForm) error {
	sealed, err := p.encrypt(s.Project, id, f, nil)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO proxies(project_id,id,host,port,username,password_cipher,remark)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, s.Project, id, f.Host, f.Port, f.Username, sealed, f.Remark)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return problem(409, "Proxy already exists")
	}
	return record(tx, s, "proxy.create", id)
}

func (p *proxyService) createProxy(r *http.Request, s Scope) (any, error) {
	var in proxyForm
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	id := newID()
	err := p.write(r.Context(), s, func(tx *sql.Tx) error { return p.insertProxy(tx, s, id, in) })
	return result{"id": id, "version": 1}, err
}

type storedProxy struct {
	ProxyAddress
	sealed []byte
}

func lockProxy(tx *sql.Tx, project, id string, version int) (storedProxy, error) {
	var row storedProxy
	var live int
	err := tx.QueryRow(`SELECT host,port,username,password_cipher,version FROM proxies
 WHERE project_id=$1 AND id=$2 FOR UPDATE`, project, id).Scan(&row.Host, &row.Port, &row.Username, &row.sealed, &live)
	if err == sql.ErrNoRows {
		return row, problem(404, "Proxy not found")
	}
	if err == nil && version != live {
		return row, problem(409, "Proxy changed")
	}
	return row, err
}

func requireUnusedProxy(tx *sql.Tx, project, id string) error {
	var busy bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT FROM proxy_bindings WHERE project_id=$1 AND proxy_id=$2)`, project, id).Scan(&busy)
	if busy {
		return problem(409, "Unbind accounts or resolve pending assignments first")
	}
	return err
}

func (p *proxyService) editProxy(r *http.Request, s Scope) (any, error) {
	var in struct {
		proxyForm
		proxyVersion
	}
	if decode(r, &in) != nil || in.Version < 1 {
		return nil, problem(400, "Invalid proxy update")
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	id := r.PathValue("proxy")
	err := p.write(r.Context(), s, func(tx *sql.Tx) error {
		row, err := lockProxy(tx, s.Project, id, in.Version)
		if err != nil {
			return err
		}
		changed := row.ProxyAddress != in.ProxyAddress || in.Password != nil && (*in.Password != "" || row.sealed != nil)
		if changed {
			if err = requireUnusedProxy(tx, s.Project, id); err != nil {
				return err
			}
			if row.sealed != nil && in.Password == nil {
				return problem(400, "Re-enter or clear the proxy password")
			}
		}
		sealed, err := p.encrypt(s.Project, id, in.proxyForm, row.sealed)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE proxies SET host=$3,port=$4,username=$5,password_cipher=$6,remark=$7,version=version+1,
 country=CASE WHEN $8 THEN '' ELSE country END,protocol=CASE WHEN $8 THEN '' ELSE protocol END,
 detected_at=CASE WHEN $8 THEN NULL ELSE detected_at END WHERE project_id=$1 AND id=$2`,
			s.Project, id, in.Host, in.Port, in.Username, sealed, in.Remark, changed)
		if err != nil {
			return uniqueErr(err)
		}
		return record(tx, s, "proxy.update", id)
	})
	return result{"id": id, "version": in.Version + 1}, err
}

func (p *proxyService) deleteProxy(r *http.Request, s Scope) (any, error) {
	var in proxyVersion
	if decode(r, &in) != nil || in.Version < 1 {
		return nil, problem(400, "Invalid proxy version")
	}
	id := r.PathValue("proxy")
	return nil, p.write(r.Context(), s, func(tx *sql.Tx) error {
		if _, err := lockProxy(tx, s.Project, id, in.Version); err != nil {
			return err
		}
		if err := requireUnusedProxy(tx, s.Project, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM proxies WHERE project_id=$1 AND id=$2`, s.Project, id); err != nil {
			return err
		}
		return record(tx, s, "proxy.delete", id)
	})
}
