package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

//go:embed login.html
var loginHTML string

var loginTmpl = template.Must(template.New("login").Parse(loginHTML))

const (
	// Finny access tokens carry a backend access token (15 min), so they must not outlive it.
	accessTTL = 10 * time.Minute
	// Finny refresh tokens carry a backend refresh token (7 days), renewed on every use.
	refreshTTL = 7 * 24 * time.Hour
)

// sealer turns small structs into opaque AES-GCM tokens, so the OAuth server needs no database:
// client ids, auth codes, access and refresh tokens are all sealed blobs keyed off FINNY_SECRET.
// Each carries a type tag so one kind can never be replayed as another, and an issue time so
// tokens can be revoked in bulk.
type sealer struct{ aead cipher.AEAD }

func newSealer(secret string) *sealer {
	key := sha256.Sum256([]byte("finny-oauth:" + secret))
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return &sealer{aead}
}

type envelope struct {
	T string          `json:"t"`
	E int64           `json:"e,omitempty"` // unix expiry, 0 = never
	I int64           `json:"i"`           // issued at, unix nanoseconds
	D json.RawMessage `json:"d"`
}

type meta struct {
	Exp time.Time
	Iat int64
}

func (s *sealer) seal(typ string, v any, ttl time.Duration) string {
	d, _ := json.Marshal(v)
	env := envelope{T: typ, I: time.Now().UnixNano(), D: d}
	if ttl > 0 {
		env.E = time.Now().Add(ttl).Unix()
	}
	plain, _ := json.Marshal(env)
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil))
}

var errBadToken = errors.New("invalid or expired token")

func (s *sealer) open(typ, tok string, v any) (meta, error) {
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return meta{}, errBadToken
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return meta{}, errBadToken
	}
	var env envelope
	if json.Unmarshal(plain, &env) != nil || env.T != typ || (env.E != 0 && time.Now().Unix() > env.E) {
		return meta{}, errBadToken
	}
	return meta{time.Unix(env.E, 0), env.I}, json.Unmarshal(env.D, v)
}

type clientInfo struct {
	RedirectURIs []string `json:"redirect_uris"`
	Name         string   `json:"name"`
}

type authReq struct {
	ClientID    string `json:"client_id"`
	RedirectURI string `json:"redirect_uri"`
	Challenge   string `json:"challenge"`
	State       string `json:"state"`
}

// grant is what code, access and refresh tokens carry. Finny never holds a signing key for the
// API: it only ever has the tokens the API itself issued to users who signed in through Finny.
type grant struct {
	UID         int64  `json:"uid"`
	ClientID    string `json:"client_id,omitempty"`
	RedirectURI string `json:"redirect_uri,omitempty"`
	Challenge   string `json:"challenge,omitempty"`
	Access      string `json:"access,omitempty"`  // backend access token (access tokens only)
	Refresh     string `json:"refresh,omitempty"` // backend refresh token (codes and refresh tokens)
}

type oauthServer struct {
	pub     string // public base URL, no trailing slash
	backend *backend
	seal    *sealer
	rev     *revoker
	boot    int64 // unix nanos at start; auth codes issued before it are refused

	mu   sync.Mutex
	used map[string]time.Time // auth codes already redeemed
}

func (o *oauthServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", o.metadata)
	mux.HandleFunc("POST /register", o.register)
	mux.HandleFunc("GET /authorize", o.authorizeForm)
	mux.HandleFunc("POST /authorize", o.authorizeSubmit)
	mux.HandleFunc("POST /token", o.token)
}

func (o *oauthServer) metadata(w http.ResponseWriter, r *http.Request) {
	utils.WriteJSON(w, 200, map[string]any{
		"issuer":                                o.pub,
		"authorization_endpoint":                o.pub + "/authorize",
		"token_endpoint":                        o.pub + "/token",
		"registration_endpoint":                 o.pub + "/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

// register is RFC 7591 dynamic client registration. Clients are public (PKCE, no secret); the
// registered redirect URIs are sealed into the client_id and re-checked on every /authorize.
func (o *oauthServer) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil || len(in.RedirectURIs) == 0 {
		oauthErr(w, 400, "invalid_client_metadata", "redirect_uris required")
		return
	}
	for _, u := range in.RedirectURIs {
		if !safeRedirect(u) {
			oauthErr(w, 400, "invalid_redirect_uri", "unsupported redirect_uri: "+u)
			return
		}
	}
	if len(in.ClientName) > 100 {
		in.ClientName = in.ClientName[:100]
	}
	id := o.seal.seal("client", clientInfo{in.RedirectURIs, in.ClientName}, 0)
	utils.WriteJSON(w, 201, map[string]any{
		"client_id":                  id,
		"client_name":                in.ClientName,
		"redirect_uris":              in.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// safeRedirect allows https, loopback http and app-private schemes, never script-ish ones.
func safeRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Host != ""
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	case "", "javascript", "data", "file", "vbscript", "about", "blob":
		return false
	}
	return true
}

func (o *oauthServer) authorizeForm(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var c clientInfo
	if _, err := o.seal.open("client", q.Get("client_id"), &c); err != nil {
		page(w, 400, loginData{Fatal: "Unknown app. Re-add Finny in your AI client."})
		return
	}
	if !slices.Contains(c.RedirectURIs, q.Get("redirect_uri")) {
		page(w, 400, loginData{Fatal: "Redirect address does not match this app's registration."})
		return
	}
	ar := authReq{q.Get("client_id"), q.Get("redirect_uri"), q.Get("code_challenge"), q.Get("state")}
	if q.Get("response_type") != "code" || ar.Challenge == "" || q.Get("code_challenge_method") != "S256" {
		redirectErr(w, r, ar, "invalid_request", "PKCE (S256) and response_type=code are required")
		return
	}
	page(w, 200, loginData{App: c.Name, Req: o.seal.seal("authreq", ar, 10*time.Minute)})
}

func (o *oauthServer) authorizeSubmit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	var ar authReq
	reqTok := r.FormValue("req")
	if _, err := o.seal.open("authreq", reqTok, &ar); err != nil {
		page(w, 400, loginData{Fatal: "This sign-in link expired. Start again from your AI client."})
		return
	}
	var c clientInfo
	o.seal.open("client", ar.ClientID, &c)
	if r.FormValue("deny") != "" {
		redirectErr(w, r, ar, "access_denied", "user denied access")
		return
	}
	s, err := o.backend.login(r.Context(), strings.TrimSpace(r.FormValue("email")), r.FormValue("password"))
	if err != nil {
		page(w, 401, loginData{App: c.Name, Req: reqTok, Email: r.FormValue("email"), Error: err.Error()})
		return
	}
	code := o.seal.seal("code", grant{UID: s.uid, ClientID: ar.ClientID, RedirectURI: ar.RedirectURI, Challenge: ar.Challenge, Refresh: s.refresh}, time.Minute)
	redirect(w, r, ar.RedirectURI, url.Values{"code": {code}, "state": {ar.State}})
}

func (o *oauthServer) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if r.ParseForm() != nil {
		oauthErr(w, 400, "invalid_request", "bad form")
		return
	}
	var g grant
	switch r.FormValue("grant_type") {
	case "authorization_code":
		code := r.FormValue("code")
		m, err := o.seal.open("code", code, &g)
		// Refusing codes minted before this process started closes the restart replay window.
		if err != nil || m.Iat < o.boot || !o.redeem(code) {
			oauthErr(w, 400, "invalid_grant", "code invalid, expired or already used")
			return
		}
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != g.Challenge ||
			r.FormValue("redirect_uri") != g.RedirectURI ||
			(r.FormValue("client_id") != "" && r.FormValue("client_id") != g.ClientID) {
			oauthErr(w, 400, "invalid_grant", "PKCE or redirect_uri mismatch")
			return
		}
		if o.rev.revoked(g.UID, m.Iat) {
			oauthErr(w, 400, "invalid_grant", "access was revoked")
			return
		}
	case "refresh_token":
		m, err := o.seal.open("refresh", r.FormValue("refresh_token"), &g)
		if err != nil || o.rev.revoked(g.UID, m.Iat) {
			oauthErr(w, 400, "invalid_grant", "refresh token invalid, expired or revoked")
			return
		}
	default:
		oauthErr(w, 400, "unsupported_grant_type", "")
		return
	}
	// Both grants end here: trade the backend refresh token for a fresh pair.
	s, err := o.backend.refresh(r.Context(), g.Refresh)
	if err != nil {
		oauthErr(w, 400, "invalid_grant", "your ExpenseTracker session expired, sign in again")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	utils.WriteJSON(w, 200, map[string]any{
		"access_token":  o.seal.seal("access", grant{UID: s.uid, Access: s.access}, accessTTL),
		"token_type":    "Bearer",
		"expires_in":    int(accessTTL.Seconds()),
		"refresh_token": o.seal.seal("refresh", grant{UID: s.uid, ClientID: g.ClientID, Refresh: s.refresh}, refreshTTL),
	})
}

// redeem marks an auth code as used; false if it was already redeemed.
func (o *oauthServer) redeem(code string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for k, t := range o.used {
		if time.Now().After(t) {
			delete(o.used, k)
		}
	}
	if _, dup := o.used[code]; dup {
		return false
	}
	o.used[code] = time.Now().Add(2 * time.Minute)
	return true
}

// verify is the MCP bearer-token check: a valid, unexpired, unrevoked sealed access token.
// The backend access token rides along in Extra for the tool handlers.
func (o *oauthServer) verify(_ context.Context, tok string, _ *http.Request) (*auth.TokenInfo, error) {
	var g grant
	m, err := o.seal.open("access", tok, &g)
	if err != nil || o.rev.revoked(g.UID, m.Iat) {
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{UserID: strconv.FormatInt(g.UID, 10), Expiration: m.Exp, Extra: map[string]any{"backend": g.Access}}, nil
}

// ---- revocation ----

// revoker holds, per user, the moment before which Finny tokens no longer count. One small JSON
// file on a volume, so a user can sign every AI app out without a database.
type revoker struct {
	mu   sync.RWMutex
	path string
	nb   map[int64]int64 // uid -> unix nanos
}

func loadRevoker(path string) *revoker {
	r := &revoker{path: path, nb: map[int64]int64{}}
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &r.nb)
	}
	return r
}

func (r *revoker) revoked(uid, iat int64) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return iat <= r.nb[uid]
}

// revokeAll invalidates every Finny token issued to uid so far. It fails (and revokes nothing)
// if the change can't be saved, so a "signed out" answer is always durable.
func (r *revoker) revokeAll(uid int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev, had := r.nb[uid]
	r.nb[uid] = time.Now().UnixNano()
	b, _ := json.Marshal(r.nb)
	tmp := r.path + ".tmp"
	err := os.WriteFile(tmp, b, 0o600)
	if err == nil {
		err = os.Rename(tmp, r.path)
	}
	if err != nil {
		if had {
			r.nb[uid] = prev
		} else {
			delete(r.nb, uid)
		}
		return err
	}
	return nil
}

// ---- helpers ----

type loginData struct {
	App, Req, Email, Error, Fatal string
}

func page(w http.ResponseWriter, status int, d loginData) {
	var buf bytes.Buffer
	if err := loginTmpl.Execute(&buf, d); err != nil {
		http.Error(w, "error", 500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func redirect(w http.ResponseWriter, r *http.Request, base string, extra url.Values) {
	u, _ := url.Parse(base)
	q := u.Query()
	for k, v := range extra {
		if v[0] != "" {
			q.Set(k, v[0])
		}
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func redirectErr(w http.ResponseWriter, r *http.Request, ar authReq, code, desc string) {
	redirect(w, r, ar.RedirectURI, url.Values{"error": {code}, "error_description": {desc}, "state": {ar.State}})
}

func oauthErr(w http.ResponseWriter, status int, code, desc string) {
	utils.WriteJSON(w, status, map[string]string{"error": code, "error_description": desc})
}
