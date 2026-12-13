package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
)

// oauthSettings is the auth panel's OAuth 2.0 section, resolved against the
// active environment. It is comparable, so the token cache can key on it.
type oauthSettings struct {
	Grant        string // "client_credentials" | "password" | "authorization_code"
	AuthURL      string
	TokenURL     string
	Redirect     string // optional loopback callback; empty picks a free port
	ClientID     string
	ClientSecret string
	AuthStyle    string // "body" (default) | "basic"
	Scope        string
	Username     string // password grant
	Password     string // password grant
}

// oauthToken is what a token endpoint returned, plus the local expiry.
type oauthToken struct {
	AccessToken  string
	RefreshToken string
	Expiry       time.Time // zero = no expiry information
}

// valid reports whether the token can be used for another 30 seconds, leaving
// room for the request that follows the check.
func (t oauthToken) valid() bool {
	if t.AccessToken == "" {
		return false
	}
	if t.Expiry.IsZero() {
		return true
	}
	return time.Now().Before(t.Expiry.Add(-30 * time.Second))
}

// oauthTokenCache keeps one token per resolved configuration for the life of
// the process: tokens are secrets, so they are never written to disk.
var oauthTokenCache = struct {
	sync.Mutex
	m map[oauthSettings]oauthToken
}{m: map[oauthSettings]oauthToken{}}

func resetOAuthTokenCache() {
	oauthTokenCache.Lock()
	oauthTokenCache.m = map[oauthSettings]oauthToken{}
	oauthTokenCache.Unlock()
}

func oauthCacheGet(cfg oauthSettings) (oauthToken, bool) {
	oauthTokenCache.Lock()
	defer oauthTokenCache.Unlock()
	tok, ok := oauthTokenCache.m[cfg]
	return tok, ok
}

func oauthCachePut(cfg oauthSettings, tok oauthToken) {
	oauthTokenCache.Lock()
	oauthTokenCache.m[cfg] = tok
	oauthTokenCache.Unlock()
}

func oauthCacheDelete(cfg oauthSettings) {
	oauthTokenCache.Lock()
	delete(oauthTokenCache.m, cfg)
	oauthTokenCache.Unlock()
}

// oauthGrantResult is an authorization-code flow's outcome, delivered from the
// effect back to the paint thread.
type oauthGrantResult struct {
	AccessToken string
	ExpiresAt   time.Time
}

// oauthFlowKey is the effect's key: the resolved OAuth settings, the connection
// settings the token exchange must honour, and a nonce so clicking 获取 Token
// again restarts the flow even with unchanged fields.
type oauthFlowKey struct {
	cfg           oauthSettings
	nonce         int
	tlsSkipVerify bool
	tlsCACert     string
	proxyMode     string
	proxyURL      string
}

func normalizeOAuthGrant(g string) string {
	switch strings.TrimSpace(g) {
	case "password", "authorization_code":
		return strings.TrimSpace(g)
	}
	return "client_credentials"
}

// normalizeOAuthStyle picks where the client credentials go: the request body
// (GitHub/Google/Microsoft style) or an HTTP Basic header (Spotify style).
func normalizeOAuthStyle(s string) string {
	if strings.TrimSpace(s) == "basic" {
		return "basic"
	}
	return "body"
}

var oauthAuthStyles = []string{"body", "basic"}

func oauthAuthStyleLabel(s string) string {
	if normalizeOAuthStyle(s) == "basic" {
		return "Basic 头"
	}
	return "请求体"
}

var oauthGrants = []string{"client_credentials", "password", "authorization_code"}

func oauthGrantLabel(g string) string {
	switch normalizeOAuthGrant(g) {
	case "password":
		return "密码模式"
	case "authorization_code":
		return "授权码（浏览器）"
	}
	return "客户端凭证"
}

// oauthSettingsOf resolves the auth panel's OAuth fields with {{var}}
// substitution; nil for every other auth type.
func oauthSettingsOf(a authConfig, envs []kv) *oauthSettings {
	if a.Type != "oauth2" {
		return nil
	}
	sub := func(s string) string { return strings.TrimSpace(substituteVars(s, envs)) }
	return &oauthSettings{
		Grant:        normalizeOAuthGrant(a.OAuthGrant),
		AuthURL:      sub(a.OAuthAuthURL),
		TokenURL:     sub(a.OAuthTokenURL),
		Redirect:     sub(a.OAuthRedirect),
		ClientID:     sub(a.OAuthClientID),
		ClientSecret: sub(a.OAuthClientSecret),
		AuthStyle:    normalizeOAuthStyle(a.OAuthAuthStyle),
		Scope:        sub(a.OAuthScope),
		Username:     sub(a.OAuthUser),
		Password:     sub(a.OAuthPass),
	}
}

// oauthStatusText is the auth panel's token chip: what the current settings
// have cached, and whether a send will fetch a token on its own.
func oauthStatusText(cfg oauthSettings) string {
	if tok, ok := oauthCacheGet(cfg); ok && tok.valid() {
		if tok.Expiry.IsZero() {
			return "Token 已缓存"
		}
		return "Token 有效，剩余 " + shortDuration(time.Until(tok.Expiry))
	}
	switch cfg.Grant {
	case "authorization_code":
		return "尚未获取 Token，请点击“获取 Token”"
	case "password":
		return "发送时自动获取 Token（密码模式）"
	}
	return "发送时自动获取 Token（客户端凭证）"
}

func shortDuration(d time.Duration) string {
	if d <= 0 {
		return "0 分钟"
	}
	if d < time.Minute {
		return strconv.Itoa(int(d.Seconds())) + " 秒"
	}
	if d < time.Hour {
		return strconv.Itoa(int(d.Minutes())) + " 分钟"
	}
	return strconv.Itoa(int(d.Hours())) + " 小时"
}

// oauthTokenResponse is the token endpoint's JSON. expires_in is loosely typed
// because providers return either a number or a string.
type oauthTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        any    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func expiresInSeconds(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	}
	return 0
}

// oauthRequestToken POSTs grant parameters to the token endpoint and parses
// the response. The client authenticates exactly one way, chosen by
// AuthStyle: credentials in the form body, or an HTTP Basic header.
func oauthRequestToken(ctx context.Context, client *http.Client, cfg oauthSettings, form url.Values) (oauthToken, error) {
	if cfg.TokenURL == "" {
		return oauthToken{}, fmt.Errorf("未填写 Token URL")
	}
	u, err := url.Parse(cfg.TokenURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return oauthToken{}, fmt.Errorf("Token URL 无效: %s", cfg.TokenURL)
	}
	if cfg.ClientID != "" {
		form.Set("client_id", cfg.ClientID)
	}
	basic := normalizeOAuthStyle(cfg.AuthStyle) == "basic"
	if cfg.ClientSecret != "" && !basic {
		form.Set("client_secret", cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic && cfg.ClientID != "" {
		req.SetBasicAuth(cfg.ClientID, cfg.ClientSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return oauthToken{}, fmt.Errorf("连接 Token 端点失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var tr oauthTokenResponse
	parseErr := json.Unmarshal(body, &tr)
	msg := tr.Error
	if tr.ErrorDescription != "" {
		if msg != "" {
			msg += ": "
		}
		msg += tr.ErrorDescription
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || tr.Error != "" {
		if msg == "" {
			msg = snippet(string(body), 240)
		}
		if msg == "" {
			msg = "空响应"
		}
		return oauthToken{}, fmt.Errorf("Token 端点返回 %s: %s", resp.Status, msg)
	}
	if parseErr != nil {
		return oauthToken{}, fmt.Errorf("Token 响应不是有效 JSON: %s", snippet(string(body), 240))
	}
	if tr.AccessToken == "" {
		return oauthToken{}, fmt.Errorf("Token 响应缺少 access_token")
	}
	tok := oauthToken{AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
	if secs := expiresInSeconds(tr.ExpiresIn); secs > 0 {
		tok.Expiry = time.Now().Add(time.Duration(secs) * time.Second)
	}
	return tok, nil
}

func snippet(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// oauthAccessToken returns a usable access token for a send: a cached token,
// a refresh when it expired, or a fresh grant. Authorization-code tokens can
// only be refreshed here; the initial grant needs the browser.
func oauthAccessToken(ctx context.Context, client *http.Client, cfg oauthSettings) (string, error) {
	prev, had := oauthCacheGet(cfg)
	if had && prev.valid() {
		return prev.AccessToken, nil
	}
	if had && prev.RefreshToken != "" {
		tok, err := oauthRequestToken(ctx, client, cfg, url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {prev.RefreshToken},
		})
		if err == nil {
			if tok.RefreshToken == "" {
				tok.RefreshToken = prev.RefreshToken
			}
			oauthCachePut(cfg, tok)
			return tok.AccessToken, nil
		}
		if cfg.Grant == "authorization_code" {
			return "", fmt.Errorf("刷新 Token 失败: %w", err)
		}
		// client-credentials/password can just grant a new token below
	}
	switch cfg.Grant {
	case "authorization_code":
		return "", fmt.Errorf("授权码模式尚未获取 Token，请在“认证”面板点击“获取 Token”")
	case "password":
		if cfg.Username == "" {
			return "", fmt.Errorf("密码模式未填写用户名")
		}
		tok, err := oauthRequestToken(ctx, client, cfg, url.Values{
			"grant_type": {"password"},
			"username":   {cfg.Username},
			"password":   {cfg.Password},
			"scope":      {cfg.Scope},
		})
		if err != nil {
			return "", err
		}
		oauthCachePut(cfg, tok)
		return tok.AccessToken, nil
	default:
		tok, err := oauthRequestToken(ctx, client, cfg, url.Values{
			"grant_type": {"client_credentials"},
			"scope":      {cfg.Scope},
		})
		if err != nil {
			return "", err
		}
		oauthCachePut(cfg, tok)
		return tok.AccessToken, nil
	}
}

// openOAuthBrowser is a variable so tests can drive the flow without a real
// browser.
var openOAuthBrowser = app.OpenURL

// oauthAuthorize runs the authorization-code + PKCE flow: a loopback listener
// receives the redirect, the system browser shows the consent page, and the
// code is exchanged at the token endpoint. It blocks until done, cancelled or
// timed out, so it belongs inside an effect.
func oauthAuthorize(ctx context.Context, client *http.Client, cfg oauthSettings) (oauthGrantResult, error) {
	if cfg.ClientID == "" {
		return oauthGrantResult{}, fmt.Errorf("未填写 Client ID")
	}
	if cfg.AuthURL == "" {
		return oauthGrantResult{}, fmt.Errorf("授权码模式需要填写授权地址")
	}
	ln, redirect, err := listenOAuthRedirect(cfg.Redirect)
	if err != nil {
		return oauthGrantResult{}, err
	}
	defer ln.Close()

	state := randomURLToken(16)
	verifier := randomURLToken(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	authURL, err := buildOAuthAuthorizeURL(cfg, redirect, state, challenge)
	if err != nil {
		return oauthGrantResult{}, err
	}

	type callback struct{ code, err string }
	resultCh := make(chan callback, 1)
	srv := &http.Server{}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		cb := callback{code: q.Get("code")}
		if e := q.Get("error"); e != "" {
			cb.err = e
			if d := q.Get("error_description"); d != "" {
				cb.err += ": " + d
			}
		} else if q.Get("state") != state {
			cb = callback{err: "state 不匹配，已拒绝这次回调"}
		} else if cb.code == "" {
			cb.err = "回调里没有授权码"
		}
		select {
		case resultCh <- cb:
		default:
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if cb.err != "" {
			_, _ = io.WriteString(w, oauthResultPage("授权失败", cb.err))
		} else {
			_, _ = io.WriteString(w, oauthResultPage("授权成功", "可以关闭此页面，回到 ApiTool 继续。"))
		}
	})
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	if err := openOAuthBrowser(authURL); err != nil {
		return oauthGrantResult{}, fmt.Errorf("无法打开浏览器: %w", err)
	}
	timer := time.NewTimer(3 * time.Minute)
	defer timer.Stop()
	var cb callback
	select {
	case cb = <-resultCh:
	case <-ctx.Done():
		return oauthGrantResult{}, ctx.Err()
	case <-timer.C:
		return oauthGrantResult{}, fmt.Errorf("等待浏览器授权超时（3 分钟）")
	}
	if cb.err != "" {
		return oauthGrantResult{}, fmt.Errorf("%s", cb.err)
	}
	tok, err := oauthRequestToken(ctx, client, cfg, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {cb.code},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	})
	if err != nil {
		return oauthGrantResult{}, err
	}
	oauthCachePut(cfg, tok)
	return oauthGrantResult{AccessToken: tok.AccessToken, ExpiresAt: tok.Expiry}, nil
}

// listenOAuthRedirect opens the callback listener. A blank redirect means a
// free loopback port; a custom one must be http on 127.0.0.1/localhost with an
// explicit port, because only a loopback listener can receive the redirect.
func listenOAuthRedirect(redirect string) (net.Listener, string, error) {
	redirect = strings.TrimSpace(redirect)
	if redirect == "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", fmt.Errorf("无法监听回调端口: %w", err)
		}
		return ln, "http://" + ln.Addr().String() + "/callback", nil
	}
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "http" {
		return nil, "", fmt.Errorf("回调地址需为 http://127.0.0.1:端口/…")
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return nil, "", fmt.Errorf("回调地址只能使用本机地址（127.0.0.1 / localhost）")
	}
	if u.Port() == "" {
		return nil, "", fmt.Errorf("回调地址需要写明端口，例如 http://127.0.0.1:8787/callback")
	}
	ln, err := net.Listen("tcp", u.Host)
	if err != nil {
		return nil, "", fmt.Errorf("无法监听回调端口 %s: %w", u.Port(), err)
	}
	return ln, redirect, nil
}

func buildOAuthAuthorizeURL(cfg oauthSettings, redirect, state, challenge string) (string, error) {
	u, err := url.Parse(cfg.AuthURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("授权地址无效: %s", cfg.AuthURL)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirect)
	if cfg.Scope != "" {
		q.Set("scope", cfg.Scope)
	}
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func randomURLToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func oauthResultPage(title, message string) string {
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head><body style="font-family:system-ui,sans-serif;padding:40px"><h2>%s</h2><p>%s</p></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(message))
}
