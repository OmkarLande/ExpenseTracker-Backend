package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// testSecret is the API's JWT secret; Finny never sees it (it only gets finnySecret).
const (
	testSecret  = "test-secret"
	testRefresh = "backend-refresh-token"
	finnySecret = "finny-test-secret-0123456789abcdef"
)

// fakeAPI stands in for the ExpenseTracker backend: one user (id 42), login + transactions list.
func fakeAPI(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["password"] != "pw123456" {
			utils.WriteJSON(w, 400, map[string]string{"error": "invalid email or password"})
			return
		}
		a, _, _ := utils.GenerateAccessToken(42, testSecret)
		utils.WriteJSON(w, 200, map[string]string{"access_token": a, "refresh_token": testRefresh})
	})
	mux.HandleFunc("POST /api/v1/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["refresh_token"] != testRefresh {
			utils.WriteJSON(w, 401, map[string]string{"error": "invalid refresh token"})
			return
		}
		a, _, _ := utils.GenerateAccessToken(42, testSecret)
		utils.WriteJSON(w, 200, map[string]string{"access_token": a, "refresh_token": testRefresh})
	})
	mux.HandleFunc("GET /api/v1/categories", func(w http.ResponseWriter, r *http.Request) {
		if c, err := utils.ValidateAccessToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), testSecret); err != nil || c.UserID != 42 {
			http.Error(w, "unauthorized", 401)
			return
		}
		utils.WriteJSON(w, 200, []map[string]any{
			{"id": 5, "name": "Groceries", "type": 1, "emoji": "", "deleted": false, "built_in": true},
			{"id": 101, "name": "Contro", "type": 2, "emoji": "🍔", "deleted": false, "built_in": false},
			{"id": 7, "name": "Rent", "type": 1, "emoji": "", "deleted": true, "built_in": true},
		})
	})
	mux.HandleFunc("GET /api/v1/transactions", func(w http.ResponseWriter, r *http.Request) {
		c, err := utils.ValidateAccessToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), testSecret)
		if err != nil || c.UserID != 42 {
			http.Error(w, "unauthorized", 401)
			return
		}
		utils.WriteJSON(w, 200, map[string]any{"items": []any{}, "q": r.URL.Query().Get("q"), "cats": r.URL.Query().Get("category_ids")})
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

type bearer struct{ tok string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return http.DefaultTransport.RoundTrip(r)
}

func TestOAuthFlowAndTool(t *testing.T) {
	api := fakeAPI(t)
	b := &backend{base: api.URL, hc: http.DefaultClient}
	var h http.Handler
	finny := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	defer finny.Close()
	pub := finny.URL
	h = newHandler(pub, b, finnySecret, loadRevoker(t.TempDir()+"/revoked.json"))
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// The landing page tells people how to connect, with this server's MCP URL.
	home, _ := http.Get(pub + "/")
	hb := make([]byte, 1<<16)
	hn, _ := home.Body.Read(hb)
	if home.StatusCode != 200 || !strings.Contains(home.Header.Get("Content-Type"), "text/html") ||
		!strings.Contains(string(hb[:hn]), pub+"/mcp") || !strings.Contains(string(hb[:hn]), "Add custom connector") {
		t.Fatalf("landing page: %d %q", home.StatusCode, home.Header.Get("Content-Type"))
	}

	// Icons, mascot and manifest are served with the right types, and pages may load same-origin images.
	for path, want := range map[string]string{"/favicon.ico": "image/x-icon", "/apple-touch-icon.png": "image/png", "/static/mascot.png": "image/png",
		"/static/icon-512.png": "image/png", "/site.webmanifest": "application/manifest+json"} {
		r, err := http.Get(pub + path)
		if err != nil || r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), want) {
			t.Fatalf("%s: %v %d %q", path, err, r.StatusCode, r.Header.Get("Content-Type"))
		}
	}
	if !strings.Contains(home.Header.Get("Content-Security-Policy"), "img-src 'self'") {
		t.Fatalf("landing page CSP blocks images")
	}

	// Clients that show the protected resource's name get "Finny MCP".
	if r, _ := http.Get(pub + "/.well-known/oauth-protected-resource"); r != nil {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		if m["resource_name"] != "Finny MCP" {
			t.Fatalf("resource_name: %v", m["resource_name"])
		}
	}

	// Unauthenticated MCP call must advertise the resource metadata.
	resp, _ := http.Post(pub+"/mcp", "application/json", strings.NewReader(`{}`))
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "oauth-protected-resource") {
		t.Fatalf("want 401 with metadata hint, got %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}

	// Dynamic registration; unsafe redirect is refused.
	reg := func(uri string) (int, map[string]any) {
		body, _ := json.Marshal(map[string]any{"client_name": "Test AI", "redirect_uris": []string{uri}})
		r, _ := http.Post(pub+"/register", "application/json", strings.NewReader(string(body)))
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return r.StatusCode, m
	}
	if code, _ := reg("javascript:alert(1)"); code != 400 {
		t.Fatalf("javascript: redirect accepted (%d)", code)
	}
	code, client := reg("http://localhost:9999/cb")
	if code != 201 {
		t.Fatalf("register: %d", code)
	}
	clientID := client["client_id"].(string)

	// Authorize: form renders, wrong password is refused, right password redirects with a code.
	verifier := "a-long-random-verifier-0123456789-abcdefghijklmnop"
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "state": {"xyz"}}
	page1, _ := http.Get(pub + "/authorize?" + q.Encode())
	buf := new(strings.Builder)
	b2 := make([]byte, 1<<14)
	n, _ := page1.Body.Read(b2)
	buf.Write(b2[:n])
	if page1.StatusCode != 200 || !strings.Contains(buf.String(), "Test AI") {
		t.Fatalf("login page: %d", page1.StatusCode)
	}
	req := strings.Split(strings.Split(buf.String(), `name="req" value="`)[1], `"`)[0]
	if r, _ := http.PostForm(pub+"/authorize", url.Values{"req": {req}, "email": {"a@b.co"}, "password": {"nope"}}); r.StatusCode != 401 {
		t.Fatalf("bad password: want 401, got %d", r.StatusCode)
	}
	newCode := func() string {
		r, _ := noRedirect.PostForm(pub+"/authorize", url.Values{"req": {req}, "email": {"a@b.co"}, "password": {"pw123456"}})
		loc, _ := url.Parse(r.Header.Get("Location"))
		if r.StatusCode != 302 || loc.Query().Get("state") != "xyz" || loc.Query().Get("code") == "" {
			t.Fatalf("authorize redirect: %d %s", r.StatusCode, r.Header.Get("Location"))
		}
		return loc.Query().Get("code")
	}
	authCode := newCode()

	// Token: wrong verifier fails, right one works once, replay fails.
	tok := func(v url.Values) (int, map[string]any) {
		r, _ := http.PostForm(pub+"/token", v)
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return r.StatusCode, m
	}
	form := func(ver string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {authCode}, "redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {ver}, "client_id": {clientID}}
	}
	good := authCode
	authCode = newCode() // a wrong verifier burns the code it was tried on
	if c, _ := tok(form("wrong")); c != 400 {
		t.Fatalf("bad verifier accepted")
	}
	authCode = good
	c, tokens := tok(form(verifier))
	if c != 200 {
		t.Fatalf("token exchange failed: %v", tokens)
	}
	if c, _ := tok(form(verifier)); c != 400 {
		t.Fatalf("auth code replay accepted")
	}
	// Refresh works and yields a usable access token.
	c, refreshed := tok(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh_token"].(string)}})
	if c != 200 {
		t.Fatalf("refresh failed: %v", refreshed)
	}
	// A refresh token must not work as an access token.
	hc := &http.Client{Transport: bearer{tokens["refresh_token"].(string)}}
	if r, _ := hc.Post(pub+"/mcp", "application/json", strings.NewReader(`{}`)); r.StatusCode != 401 {
		t.Fatalf("refresh token accepted as access token")
	}

	// Real MCP session with the access token: tools are listed and list_transactions reaches the backend as user 42.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: pub + "/mcp", HTTPClient: &http.Client{Transport: bearer{refreshed["access_token"].(string)}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if si := cs.InitializeResult().ServerInfo; si.Title != "Finny MCP" || len(si.Icons) == 0 || !strings.HasPrefix(si.Icons[0].Source, pub+"/static/") {
		t.Fatalf("server info: %+v", si)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 12 {
		t.Fatalf("tools: %v %v", len(tools.Tools), err)
	}
	// list_categories reads the live list (custom, emoji, deleted) and its description hard-codes no ids.
	for _, tl := range tools.Tools {
		if tl.Name == "list_categories" && (strings.Contains(tl.Description, "Entertainment") || strings.Contains(tl.Description, "1=")) {
			t.Fatalf("list_categories description still hard-codes the built-ins: %q", tl.Description)
		}
	}
	cats, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_categories"})
	if err != nil || cats.IsError {
		t.Fatalf("list_categories: %v %+v", err, cats)
	}
	ct := cats.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(ct, `"id":101`) || !strings.Contains(ct, "🍔") || !strings.Contains(ct, `"deleted":true`) {
		t.Fatalf("live categories not passed through: %s", ct)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_transactions", Arguments: map[string]any{"query": "tea", "category": []int{4, 5}}})
	if err != nil || res.IsError {
		t.Fatalf("call: %v %+v", err, res)
	}
	out := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(out, `"q":"tea"`) || !strings.Contains(out, `"cats":"4,5"`) {
		t.Fatalf("filters not forwarded: %s", out)
	}

	// sign_out_everywhere revokes the access token that called it, and the refresh token too.
	if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "sign_out_everywhere"}); err != nil || res.IsError {
		t.Fatalf("sign_out_everywhere: %v %+v", err, res)
	}
	hc2 := &http.Client{Transport: bearer{refreshed["access_token"].(string)}}
	if r, _ := hc2.Post(pub+"/mcp", "application/json", strings.NewReader(`{}`)); r.StatusCode != 401 {
		t.Fatalf("revoked access token still accepted")
	}
	if c, _ := tok(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshed["refresh_token"].(string)}}); c != 400 {
		t.Fatalf("revoked refresh token still accepted")
	}
	// Signing in again afterwards works.
	authCode = newCode()
	if c, _ := tok(form(verifier)); c != 200 {
		t.Fatalf("sign-in after revoke failed")
	}

	// A code minted before a restart is refused by the new process.
	authCode = newCode()
	h = newHandler(pub, b, finnySecret, loadRevoker(t.TempDir()+"/r.json"))
	if c, _ := tok(form(verifier)); c != 400 {
		t.Fatalf("pre-restart auth code accepted")
	}
}

func TestForwardsCallerIP(t *testing.T) {
	var got string
	api := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("X-Forwarded-For") }))
	defer api.Close()
	b := &backend{base: api.URL, hc: api.Client()}
	ctx := withClient(context.Background(), http.Header{"X-Forwarded-For": {"198.51.100.1"}})
	for name, call := range map[string]func(){
		"login": func() { b.login(ctx, "a@b.co", "x") },
		"tool":  func() { b.do(ctx, "tok", "GET", "/categories", nil, nil) },
	} {
		got = ""
		if call(); got != "198.51.100.1" {
			t.Errorf("%s forwarded %q", name, got)
		}
	}
}
