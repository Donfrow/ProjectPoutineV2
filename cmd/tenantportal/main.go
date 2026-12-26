// The local tenant portal binds only loopback and never accepts a caller-selected upstream.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"io"
	"log"
	"math/big"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"projectpoutinev2/internal/reportwire"
	"projectpoutinev2/internal/wirejson"
)

const upstream = "https://localhost:28443"

//go:embed admin/*.js admin/*.css
var setupFiles embed.FS

const sessionCookie = "__Host-poutinev2"

var roles = []string{"admin", "agent", "supervisor", "reporting", "quality"}
var hostname = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{1,38}[a-z0-9])\.(?:portal|(` + strings.Join(roles, "|") + `))\.localhost$`)
var pathChars = regexp.MustCompile(`^/[a-zA-Z0-9_/-]+$`)
var receiptPath = regexp.MustCompile(`^/api/admin/intake/[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func initialize(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	cert := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Project Poutine local portal"},
		NotBefore: time.Now().Add(-time.Minute * 5), NotAfter: time.Now().AddDate(1, 0, 0),
		DNSNames: []string{"*.portal.localhost"}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, role := range roles {
		cert.DNSNames = append(cert.DNSNames, "*."+role+".localhost")
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	write := func(name, kind string, data []byte) error {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if err = pem.Encode(f, &pem.Block{Type: kind, Bytes: data}); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	if err = write("tls.key", "PRIVATE KEY", keyDER); err != nil {
		return err
	}
	return write("tls.crt", "CERTIFICATE", der)
}

func main() {
	initCert := flag.Bool("init", false, "create an isolated portal certificate and exit")
	runtime := flag.String("runtime", "bin/projectpoutine-v2", "local platform runtime")
	flag.Parse()
	dir := filepath.Join(*runtime, "portal")
	if *initCert {
		if initialize(dir) != nil {
			log.Fatal("Cannot initialize portal certificate. Existing files are never overwritten.")
		}
		return
	}
	ca, err := os.ReadFile(filepath.Join(*runtime, "platform-ca.pem"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(ca) {
		log.Fatal("Platform CA unavailable")
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "localhost:28443" && addr != "localhost:28446" {
				return nil, errors.New("unexpected upstream")
			}
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp4", strings.Replace(addr, "localhost", "127.0.0.1", 1))
		},
		MaxConnsPerHost: 64, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	p := portal{client: &http.Client{Transport: transport, Timeout: 45 * time.Second}}
	// Do not let a browser coalesce distinct tenant hosts onto a shared HTTP/2
	// connection. Every request must match its own TLS server name.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	srv := http.Server{Addr: "127.0.0.1:28445", Handler: p, Protocols: protocols, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 70 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ErrorLog: log.New(io.Discard, "", 0)}
	if srv.ListenAndServeTLS(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")) != nil {
		log.Fatal("Portal listener unavailable")
	}
}

type portal struct{ client *http.Client }

type account struct {
	TenantID   string `json:"tenantId"`
	UserID     string `json:"userId"`
	TenantSlug string `json:"tenantSlug"`
	Role       string `json:"role"`
}

func (a account) matches(host []string) bool {
	if a.TenantSlug != host[1] || (host[2] != "" && host[2] != a.Role) {
		return false
	}
	for _, role := range roles {
		if role == a.Role {
			return true
		}
	}
	return false
}

func fail(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": http.StatusText(code)})
}

func (p portal) send(ctx context.Context, method, path, query string, body io.Reader, cookie *http.Cookie, byteRange string) (*http.Response, error) {
	target := upstream
	if path == "/api/admin/setup" || path == "/api/admin/setup/preview" {
		target = "https://localhost:28446"
	}
	req, err := http.NewRequestWithContext(ctx, method, target+path, body)
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = query
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", target)
	}
	if cookie != nil {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie.Value})
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	if strings.HasPrefix(path, reportwire.Path) {
		reportwire.Prepare(req)
	}
	client := *p.client
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		res.Body.Close()
		return nil, errors.New("redirect denied")
	}
	return res, nil
}

func copyResult(w http.ResponseWriter, res *http.Response, body io.Reader) {
	for _, name := range []string{"Content-Type", "Content-Disposition", "Content-Security-Policy", "Permissions-Policy", "Content-Range", "Accept-Ranges", "Retry-After"} {
		if v := res.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	io.Copy(w, body)
}

func readBounded(r io.Reader, n int64) ([]byte, bool) {
	data, err := io.ReadAll(io.LimitReader(r, n+1))
	return data, err == nil && int64(len(data)) <= n
}

func (p portal) login(w http.ResponseWriter, r *http.Request, host []string) {
	data, ok := readBounded(r.Body, 16<<10)
	var in struct {
		Tenant   string `json:"tenant"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !ok || !wirejson.Decode(data, &in) || in.Tenant != host[1] {
		fail(w, 403)
		return
	}
	res, err := p.send(r.Context(), "POST", "/api/login", "", bytes.NewReader(data), nil, "")
	if err != nil {
		fail(w, 502)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		copyResult(w, res, res.Body)
		return
	}
	var cookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == sessionCookie {
			if cookie != nil {
				fail(w, 502)
				return
			}
			cookie = c
		}
	}
	if cookie == nil || cookie.Value == "" {
		fail(w, 502)
		return
	}
	var a account
	data, ok = readBounded(res.Body, 32<<10)
	if !ok || json.Unmarshal(data, &a) != nil || !a.matches(host) || cookie.Domain != "" || cookie.Path != "/" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := p.send(ctx, "POST", "/api/logout", "", strings.NewReader("{}"), cookie, "")
		if err != nil {
			fail(w, 502)
			return
		}
		out.Body.Close()
		if out.StatusCode >= 300 {
			fail(w, 502)
			return
		}
		fail(w, 403)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: cookie.Value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 8 * 3600})
	copyResult(w, res, bytes.NewReader(data))
}

func (p portal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.TLS == nil || r.Host != r.TLS.ServerName+":28445" || r.URL.RawPath != "" || r.URL.EscapedPath() != r.URL.Path {
		fail(w, 403)
		return
	}
	host := hostname.FindStringSubmatch(r.TLS.ServerName)
	if host == nil {
		fail(w, 403)
		return
	}
	for name := range r.Header {
		key := strings.ToLower(name)
		if key == "forwarded" || strings.HasPrefix(key, "x-forwarded-") || key == "authorization" {
			fail(w, 403)
			return
		}
	}
	path := r.URL.Path
	read := r.Method == "GET"
	export := strings.HasPrefix(path, reportwire.Path)
	if export && !reportwire.ValidRequest(r) {
		fail(w, 403)
		return
	}
	// Browser invitations are generated relative to the workspace origin.
	// Keep the fragment in the browser and the visitor cookie on the chat host.
	if read && path == "/chat" && r.URL.RawQuery == "" {
		w.Header().Set("Location", upstream+"/chat")
		w.WriteHeader(http.StatusFound)
		return
	}
	if origins := r.Header.Values("Origin"); (!read || len(origins) > 0) && (len(origins) != 1 || origins[0] != "https://"+r.Host) {
		fail(w, 403)
		return
	}
	if !read {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
			fail(w, 403)
			return
		}
	}
	setupHost := host[2] == "" || host[2] == "admin"
	if setupHost && read && strings.HasPrefix(path, "/assets/admin/") && r.URL.RawQuery == "" {
		data, err := setupFiles.ReadFile(strings.TrimPrefix(path, "/assets/"))
		if err != nil {
			fail(w, 404)
			return
		}
		w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(path)))
		w.Write(data)
		return
	}
	if read && (path == "/" || path == "/assets/app.css" || path == "/assets/locale.js" || path == "/assets/app.js" || path == "/assets/recording.js" ||
		path == "/assets/campaigns.js" || path == "/assets/priority.js" || path == "/assets/rehearsals.js" ||
		path == "/assets/core-tools.js" || path == "/assets/schedules.js" || path == "/assets/media-library.js" ||
		path == "/assets/reports.js" || path == "/assets/work-history.js" ||
		path == "/assets/workspace-stream.js" || path == "/assets/whatsapp.js" || path == "/assets/quality-feedback.js" || path == "/assets/dial.js" || path == "/assets/phone.js") {
		if r.URL.RawQuery != "" {
			fail(w, 403)
			return
		}
		res, err := p.send(r.Context(), "GET", path, "", nil, nil, "")
		if err != nil {
			fail(w, 502)
			return
		}
		defer res.Body.Close()
		if path != "/" || res.StatusCode != 200 {
			copyResult(w, res, res.Body)
			return
		}
		html, ok := readBounded(res.Body, 2<<20)
		const marker = `<input name="tenant"`
		if !ok || bytes.Count(html, []byte(marker)) != 1 {
			fail(w, 502)
			return
		}
		hint := host[1]
		if setupHost {
			const setupTags = `<link rel="stylesheet" href="/assets/admin/shell.css"><link rel="stylesheet" href="/assets/admin/canvas.css"><link rel="stylesheet" href="/assets/admin/inspector.css"><link rel="stylesheet" href="/assets/admin/simulator.css"><link rel="stylesheet" href="/assets/admin/ivr.css"><link rel="stylesheet" href="/assets/admin/directory.css"><link rel="stylesheet" href="/assets/admin/rules.css"><script defer src="/assets/admin/directory.js"></script><script defer src="/assets/admin/people.js"></script><script defer src="/assets/admin/routing.js"></script><script defer src="/assets/admin/dialing.js"></script><script defer src="/assets/admin/settings.js"></script><script defer src="/assets/admin/shell.js"></script><script defer src="/assets/admin/canvas.js"></script><script defer src="/assets/admin/inspector.js"></script><script defer src="/assets/admin/simulator.js"></script><script defer src="/assets/admin/combined.js"></script><script defer src="/assets/admin/ivr.js"></script><script defer src="/assets/admin/expression-parser.js"></script><script defer src="/assets/admin/rules.js"></script></body>`
			html = bytes.Replace(html, []byte("</body>"), []byte(setupTags), 1)
		}
		if host[2] != "" {
			hint += " · " + host[2]
		}
		html = bytes.Replace(html, []byte(marker), []byte(`<strong translate="no">`+hint+`</strong><input name="tenant" readonly value="`+host[1]+`"`), 1)
		copyResult(w, res, bytes.NewReader(html))
		return
	}
	cookies := r.CookiesNamed(sessionCookie)
	if len(cookies) > 1 {
		fail(w, 403)
		return
	}
	if path == "/api/login" && r.Method == "POST" && r.URL.RawQuery == "" {
		p.login(w, r, host)
		return
	}
	session := path == "/api/session" && read
	logout := path == "/api/logout" && r.Method == "POST"
	role := ""
	if !session && !logout {
		if !pathChars.MatchString(path) || strings.Contains(path, "//") || !allowedRoute(r) {
			fail(w, 403)
			return
		}
		role = strings.Split(path, "/")[2]
		if host[2] != "" && !workspaceRoleAllowed(role, host[2]) {
			fail(w, 403)
			return
		}
	}
	if len(cookies) != 1 || cookies[0].Value == "" {
		fail(w, 401)
		return
	}
	check, err := p.send(r.Context(), "GET", "/api/session", "", nil, cookies[0], "")
	if err != nil {
		fail(w, 502)
		return
	}
	data, ok := readBounded(check.Body, 32<<10)
	check.Body.Close()
	if check.StatusCode == 401 || check.StatusCode == 403 {
		fail(w, check.StatusCode)
		return
	}
	var a account
	if !ok || check.StatusCode != 200 || json.Unmarshal(data, &a) != nil {
		fail(w, 502)
		return
	}
	if !a.matches(host) || (role != "" && !workspaceRoleAllowed(role, a.Role)) {
		fail(w, 403)
		return
	}
	if !reportwire.MatchesViewer(r.Header, a.TenantID, a.UserID) {
		fail(w, 401)
		return
	}
	if path == "/api/agent/updates/stream" || path == "/api/supervisor/updates/stream" {
		p.proxyStream(w, r, cookies[0])
		return
	}
	if session {
		copyResult(w, check, bytes.NewReader(data))
		return
	}
	var body io.Reader
	if !read {
		limit := int64(2 << 20)
		if export {
			limit = 16 << 10
		}
		payload, ok := readBounded(r.Body, limit)
		if !ok {
			fail(w, 413)
			return
		}
		body = bytes.NewReader(payload)
	}
	res, err := p.send(r.Context(), r.Method, path, r.URL.RawQuery, body, cookies[0], r.Header.Get("Range"))
	if err != nil {
		fail(w, 502)
		return
	}
	defer res.Body.Close()
	if export {
		if !reportwire.CopyResponse(w, r.Method, res) {
			fail(w, 502)
		}
		return
	}
	if logout && res.StatusCode < 300 {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	}
	if path == "/api/admin/interactions" && (res.StatusCode == http.StatusCreated || res.StatusCode == http.StatusAccepted) {
		if location := res.Header.Get("Location"); receiptPath.MatchString(location) {
			w.Header().Set("Location", location)
		}
	}
	copyResult(w, res, res.Body)
}
