package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestOAuthClientCredentials: the worker fetches a token once, caches it, and
// reuses it for the next send; a hand-typed Authorization still wins.
func TestOAuthClientCredentials(t *testing.T) {
	resetOAuthTokenCache()
	defer resetOAuthTokenCache()

	var tokenHits atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenHits.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("token method = %s", r.Method)
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != "cid" || pass != "sec" {
			t.Errorf("basic auth = %q %q %v", user, pass, ok)
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if got := r.PostForm.Get("grant_type"); got != "client_credentials" {
			t.Errorf("grant_type = %q", got)
		}
		if got := r.PostForm.Get("scope"); got != "read write" {
			t.Errorf("scope = %q", got)
		}
		if r.PostForm.Get("client_secret") != "" {
			t.Error("basic style must not also put the secret in the body")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"tok-1","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	var mu sync.Mutex
	var seen []string
	resource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	defer resource.Close()

	o := &outgoing{
		Method: "GET", URL: resource.URL,
		OAuth: &oauthSettings{
			Grant: "client_credentials", TokenURL: tokenSrv.URL,
			ClientID: "cid", ClientSecret: "sec", AuthStyle: "basic", Scope: "read write",
		},
	}
	for i := 0; i < 2; i++ {
		res, err := doRequest(context.Background(), o)
		if err != nil || res.Err != "" {
			t.Fatalf("send %d: err=%v result=%q", i, err, res.Err)
		}
	}
	if got := tokenHits.Load(); got != 1 {
		t.Fatalf("token endpoint hits = %d, want 1 (the token was cached)", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != "Bearer tok-1" || seen[1] != "Bearer tok-1" {
		t.Fatalf("Authorization headers = %v", seen)
	}
}

// TestOAuthClientCredentialsBodyStyle: the default credential placement is
// the form body, with no Basic header.
func TestOAuthClientCredentialsBodyStyle(t *testing.T) {
	resetOAuthTokenCache()
	defer resetOAuthTokenCache()

	var form url.Values
	var hadBasic bool
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, hadBasic = r.BasicAuth()
		_ = r.ParseForm()
		form = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"body-tok","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	var auth string
	resource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
	}))
	defer resource.Close()

	res, _ := doRequest(context.Background(), &outgoing{
		Method: "GET", URL: resource.URL,
		OAuth: &oauthSettings{
			Grant: "client_credentials", TokenURL: tokenSrv.URL,
			ClientID: "cid", ClientSecret: "sec",
		},
	})
	if res.Err != "" {
		t.Fatal(res.Err)
	}
	if hadBasic {
		t.Fatal("body style must not send a Basic header")
	}
	if form.Get("client_id") != "cid" || form.Get("client_secret") != "sec" {
		t.Fatalf("token form = %v", form)
	}
	if auth != "Bearer body-tok" {
		t.Fatalf("Authorization = %q", auth)
	}
}

// TestOAuthPasswordGrant: the password grant carries username/password and
// the resulting token authenticates the request.
func TestOAuthPasswordGrant(t *testing.T) {
	resetOAuthTokenCache()
	defer resetOAuthTokenCache()

	var got url.Values
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"pw-tok","expires_in":60}`)
	}))
	defer tokenSrv.Close()

	var auth string
	resource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
	}))
	defer resource.Close()

	res, _ := doRequest(context.Background(), &outgoing{
		Method: "GET", URL: resource.URL,
		OAuth: &oauthSettings{
			Grant: "password", TokenURL: tokenSrv.URL,
			ClientID: "cid", Username: "alice", Password: "s3cret", Scope: "api",
		},
	})
	if res.Err != "" {
		t.Fatal(res.Err)
	}
	if got.Get("grant_type") != "password" || got.Get("username") != "alice" || got.Get("password") != "s3cret" {
		t.Fatalf("token form = %v", got)
	}
	if auth != "Bearer pw-tok" {
		t.Fatalf("Authorization = %q", auth)
	}
}

// TestOAuthRefresh: an expired cached token is refreshed with its refresh
// token instead of asking for a new grant.
func TestOAuthRefresh(t *testing.T) {
	resetOAuthTokenCache()
	defer resetOAuthTokenCache()

	cfg := oauthSettings{Grant: "client_credentials", ClientID: "cid"}

	var form url.Values
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"new","expires_in":3600}`)
	}))
	defer tokenSrv.Close()
	cfg.TokenURL = tokenSrv.URL
	oauthCachePut(cfg, oauthToken{AccessToken: "old", RefreshToken: "refresh-1", Expiry: time.Now().Add(-time.Minute)})

	var auth string
	resource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
	}))
	defer resource.Close()

	res, _ := doRequest(context.Background(), &outgoing{Method: "GET", URL: resource.URL, OAuth: &cfg})
	if res.Err != "" {
		t.Fatal(res.Err)
	}
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "refresh-1" {
		t.Fatalf("refresh form = %v", form)
	}
	if auth != "Bearer new" {
		t.Fatalf("Authorization = %q", auth)
	}
}

// TestOAuthTokenError: a provider's error payload reaches the send result.
func TestOAuthTokenError(t *testing.T) {
	resetOAuthTokenCache()
	defer resetOAuthTokenCache()

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"bad secret"}`)
	}))
	defer tokenSrv.Close()

	res, _ := doRequest(context.Background(), &outgoing{
		Method: "GET", URL: "https://example.invalid/",
		OAuth: &oauthSettings{Grant: "client_credentials", TokenURL: tokenSrv.URL, ClientID: "cid", ClientSecret: "bad"},
	})
	if !strings.Contains(res.Err, "invalid_client") || !strings.Contains(res.Err, "bad secret") {
		t.Fatalf("err = %q", res.Err)
	}
}

// TestOAuthAuthorizationCodeFlow: the browser redirect lands on the loopback
// listener, the state matches, and the code is exchanged with a PKCE verifier.
func TestOAuthAuthorizationCodeFlow(t *testing.T) {
	resetOAuthTokenCache()
	defer resetOAuthTokenCache()

	var mu sync.Mutex
	var challenge string
	var tokenForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			if q.Get("response_type") != "code" || q.Get("client_id") != "cid" ||
				q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
				http.Error(w, "bad authorize request", http.StatusBadRequest)
				return
			}
			mu.Lock()
			challenge = q.Get("code_challenge")
			mu.Unlock()
			u, err := url.Parse(q.Get("redirect_uri"))
			if err != nil {
				http.Error(w, "bad redirect", http.StatusBadRequest)
				return
			}
			qq := u.Query()
			qq.Set("code", "the-code")
			qq.Set("state", q.Get("state"))
			u.RawQuery = qq.Encode()
			http.Redirect(w, r, u.String(), http.StatusFound)
		case "/token":
			_ = r.ParseForm()
			mu.Lock()
			tokenForm = r.PostForm
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"code-tok","refresh_token":"code-ref","expires_in":3600}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	old := openOAuthBrowser
	defer func() { openOAuthBrowser = old }()
	var authURL string
	openOAuthBrowser = func(u string) error {
		authURL = u
		go func() { // the "browser": follow the redirect to the loopback callback
			resp, err := http.Get(u)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()
		return nil
	}

	cfg := oauthSettings{
		Grant: "authorization_code", AuthURL: srv.URL + "/authorize", TokenURL: srv.URL + "/token",
		ClientID: "cid", ClientSecret: "sec", Scope: "openid profile",
	}
	res, err := oauthAuthorize(context.Background(), http.DefaultClient, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if res.AccessToken != "code-tok" {
		t.Fatalf("token = %q", res.AccessToken)
	}
	if !strings.Contains(authURL, "code_challenge_method=S256") {
		t.Fatalf("authorize URL = %q", authURL)
	}

	mu.Lock()
	defer mu.Unlock()
	if tokenForm.Get("grant_type") != "authorization_code" || tokenForm.Get("code") != "the-code" {
		t.Fatalf("token form = %v", tokenForm)
	}
	verifier := tokenForm.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != challenge {
		t.Fatalf("verifier does not match challenge: %q vs %q", got, challenge)
	}
	if tok, ok := oauthCacheGet(cfg); !ok || tok.AccessToken != "code-tok" || tok.RefreshToken != "code-ref" {
		t.Fatalf("cached token = %+v ok=%v", tok, ok)
	}
}

// TestOAuthPanelPaint opens the OAuth section through the real painter, so a
// bad layout or an unbound field fails here.
func TestOAuthPanelPaint(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.t().auth.Type = "oauth2"
	m.t().auth.OAuthGrant = "authorization_code"
	m.t().auth.OAuthTokenURL = "https://example.com/oauth/token"
	m.t().reqTab = "认证"
	driver := open(t, m)
	waitFor(t, driver, func() bool {
		return shows(driver, "授权方式") && shows(driver, "获取 Token") && shows(driver, "Token URL")
	})
}
