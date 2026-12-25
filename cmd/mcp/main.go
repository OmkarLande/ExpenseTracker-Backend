// Finny is an MCP server (Streamable HTTP at /mcp) in front of the ExpenseTracker API.
// It is its own OAuth 2.1 authorization server, so any MCP client can connect and sign in.
// It deliberately does not know the API's JWT secret: it only holds tokens the API issued to
// users who signed in through it.
package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ExpenseTracker-Backend/internal/utils"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

//go:embed landing.html
var landingHTML string

//go:embed static
var staticFS embed.FS

var landingTmpl = template.Must(template.New("landing").Parse(landingHTML))

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	secret := os.Getenv("FINNY_SECRET")
	if len(secret) < 32 {
		log.Fatal("FINNY_SECRET must be set to at least 32 characters (e.g. `openssl rand -hex 32`)")
	}
	pub := strings.TrimRight(env("FINNY_PUBLIC_URL", "https://finny.ogom.in"), "/")
	b := &backend{base: strings.TrimRight(env("BACKEND_URL", "http://backend:8090"), "/"), hc: &http.Client{Timeout: 20 * time.Second}}

	dir := env("FINNY_DATA_DIR", "/data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("[WARNING] %s is not writable (%v): sign_out_everywhere will fail", dir, err)
	}
	rev := loadRevoker(filepath.Join(dir, "revoked.json"))

	addr := ":" + env("FINNY_PORT", "8091")
	log.Println("Finny listening on " + addr + " as " + pub)
	// No read or write timeout: /mcp holds streams open.
	srv := &http.Server{Addr: addr, Handler: newHandler(pub, b, secret, rev), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	log.Fatal(srv.ListenAndServe())
}

func newHandler(pub string, b *backend, secret string, rev *revoker) http.Handler {
	o := &oauthServer{pub: pub, backend: b, seal: newSealer(secret), rev: rev, boot: time.Now().UnixNano(), used: map[string]time.Time{}}

	srv := mcp.NewServer(&mcp.Implementation{
		Name:        "finny",
		Title:       "Finny MCP",
		Description: "Your Finny expenses, income and reports for any AI.",
		Version:     "1.0.0",
		WebsiteURL:  pub,
		Icons: []mcp.Icon{
			{Source: pub + "/static/icon-512.png", MIMEType: "image/png", Sizes: []string{"512x512"}},
			{Source: pub + "/static/icon-192.png", MIMEType: "image/png", Sizes: []string{"192x192"}},
			{Source: pub + "/static/favicon-32.png", MIMEType: "image/png", Sizes: []string{"32x32"}},
		},
	}, &mcp.ServerOptions{
		Instructions: "Finny manages the user's personal expenses and income. Call list_categories (live, includes the user's own categories) to map names to category ids. Amounts are in the user's currency; dates are RFC3339.",
	})
	registerTools(srv, b, rev)

	meta := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               pub + "/mcp",
		ResourceName:           "Finny MCP",
		ResourceDocumentation:  pub,
		AuthorizationServers:   []string{pub},
		BearerMethodsSupported: []string{"header"},
	})
	mcpHandler := auth.RequireBearerToken(o.verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: pub + "/.well-known/oauth-protected-resource",
	})(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))

	mux := http.NewServeMux()
	o.routes(mux)
	mux.Handle("/.well-known/oauth-protected-resource", meta)
	mux.Handle("/.well-known/oauth-protected-resource/mcp", meta)
	mux.Handle("/mcp", mcpHandler)
	// Icons, mascot and manifest. Browsers ask for /favicon.ico and /apple-touch-icon.png at the root.
	assets, _ := fs.Sub(staticFS, "static")
	asset := func(name, ctype string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			b, err := fs.ReadFile(assets, name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", ctype)
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.Write(b)
		}
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(assets)))
	mux.HandleFunc("GET /favicon.ico", asset("favicon.ico", "image/x-icon"))
	mux.HandleFunc("GET /apple-touch-icon.png", asset("apple-touch-icon.png", "image/png"))
	mux.HandleFunc("GET /site.webmanifest", asset("site.webmanifest", "application/manifest+json"))

	var landing bytes.Buffer
	if err := landingTmpl.Execute(&landing, map[string]string{"URL": pub + "/mcp", "Base": pub}); err != nil {
		log.Fatal(err)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Frame-Options", "DENY")
		w.Write(landing.Bytes())
	})
	return cors(mux)
}

// cors lets browser-based MCP clients (e.g. the inspector) reach discovery, token and MCP endpoints.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID")
		h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		h.Set("Access-Control-Expose-Headers", "Mcp-Session-Id, WWW-Authenticate")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r.WithContext(withClient(r.Context(), r.Header)))
	})
}

type clientKey struct{}

// withClient remembers who called Finny, so the API rate limits that person and not all of Finny.
func withClient(ctx context.Context, h http.Header) context.Context {
	return context.WithValue(ctx, clientKey{}, h.Get("X-Forwarded-For"))
}

func forwardClient(ctx context.Context, req *http.Request) {
	if ip, _ := ctx.Value(clientKey{}).(string); ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
}

// backend talks to the ExpenseTracker REST API with tokens the API itself issued.
type backend struct {
	base string
	hc   *http.Client
}

type session struct {
	uid             int64
	access, refresh string
}

func (b *backend) login(ctx context.Context, email, password string) (*session, error) {
	return b.tokens(ctx, "/auth/login", map[string]string{"email": email, "password": password})
}

func (b *backend) refresh(ctx context.Context, refresh string) (*session, error) {
	return b.tokens(ctx, "/auth/refresh", map[string]string{"refresh_token": refresh})
}

func (b *backend) tokens(ctx context.Context, path string, in map[string]string) (*session, error) {
	body, _ := json.Marshal(in)
	req, _ := http.NewRequestWithContext(ctx, "POST", b.base+"/api/v1"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	forwardClient(ctx, req)
	resp, err := b.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach the ExpenseTracker API")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return nil, fmt.Errorf("%s", e.Error)
		}
		return nil, fmt.Errorf("sign-in failed")
	}
	var t struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if json.Unmarshal(raw, &t) != nil || t.AccessToken == "" || t.RefreshToken == "" {
		return nil, fmt.Errorf("sign-in failed")
	}
	// The token came straight from the API over the internal network, so reading the user id
	// without verifying a signature is fine (and Finny has no key to verify with).
	var claims utils.TokenClaims
	if _, _, err := jwt.NewParser().ParseUnverified(t.AccessToken, &claims); err != nil || claims.UserID == 0 {
		return nil, fmt.Errorf("sign-in failed")
	}
	return &session{claims.UserID, t.AccessToken, t.RefreshToken}, nil
}

// do calls the API with the user's access token and returns the raw JSON body; non-2xx becomes an error.
func (b *backend) do(ctx context.Context, token, method, path string, q url.Values, body any) (string, error) {
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	u := b.base + "/api/v1" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	forwardClient(ctx, req)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach the ExpenseTracker API")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("API %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return string(raw), nil
}
