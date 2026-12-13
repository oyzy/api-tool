package main

import (
	"context"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requestResult runs one outgoing snapshot and returns its result.
func requestResult(t *testing.T, o *outgoing) httpResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := doRequest(ctx, o)
	if err != nil {
		t.Fatalf("doRequest: %v", err)
	}
	return res
}

// TestCookieSessionPersistsAcrossRequests: the jar stores what a response sets
// and every later send carries it, until the manager clears it.
func TestCookieSessionPersistsAcrossRequests(t *testing.T) {
	m := newModel()
	freshTabs(m)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "secret-token", Path: "/", HttpOnly: true})
			http.SetCookie(w, &http.Cookie{Name: "theme", Value: "dark", Path: "/"})
			_, _ = w.Write([]byte("logged in"))
		case "/me":
			if ck, err := r.Cookie("session"); err != nil || ck.Value != "secret-token" {
				http.Error(w, "no session", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("ok"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m.t().url = srv.URL + "/login"
	if res := requestResult(t, m.buildOutgoing()); res.Status != http.StatusOK || res.Err != "" {
		t.Fatalf("login = %+v", res)
	}
	rows := m.jar.list()
	if len(rows) != 2 {
		t.Fatalf("cookies = %+v, want the two set by /login", rows)
	}
	if rows[0].Name == "" || rows[0].Value == "" {
		t.Fatalf("cookie row = %+v", rows[0])
	}

	m.t().url = srv.URL + "/me"
	if res := requestResult(t, m.buildOutgoing()); res.Status != http.StatusOK || !strings.Contains(res.Body, "ok") {
		t.Fatalf("/me = %+v, want the session cookie", res)
	}

	m.jar.clear()
	if rows := m.jar.list(); len(rows) != 0 {
		t.Fatalf("after clear: %+v", rows)
	}
	if res := requestResult(t, m.buildOutgoing()); res.Status != http.StatusUnauthorized {
		t.Fatalf("/me after clear = %+v, want 401", res)
	}
}

// TestSettingsDialogsPaint opens the new dialogs through the real painter, so
// a bad layout or unbound field fails here rather than in the window.
func TestSettingsDialogsPaint(t *testing.T) {
	t.Run("connection", func(t *testing.T) {
		m := newModel()
		freshTabs(m)
		m.openConnSettings()
		driver := open(t, m)
		waitFor(t, driver, func() bool {
			return shows(driver, "连接设置") && shows(driver, "跳过证书校验")
		})
	})
	t.Run("history", func(t *testing.T) {
		m := newModel()
		freshTabs(m)
		m.openHistorySettings()
		driver := open(t, m)
		waitFor(t, driver, func() bool {
			return shows(driver, "历史设置") && shows(driver, "保留快照条数")
		})
	})
	t.Run("cookies", func(t *testing.T) {
		m := newModel()
		freshTabs(m)
		m.jar.SetCookies(&url.URL{Scheme: "https", Host: "api.example.com"}, []*http.Cookie{
			{Name: "sid", Value: "secret", Path: "/", HttpOnly: true},
		})
		m.cookiesOpen = true
		driver := open(t, m)
		waitFor(t, driver, func() bool {
			return shows(driver, "Cookie 管理") && shows(driver, "api.example.com /")
		})
	})
}

func TestRedactSensitiveHeaders(t *testing.T) {
	in := []kv{
		{Key: "Authorization", Value: "Bearer topsecret"},
		{Key: "Set-Cookie", Value: "sid=secret; Path=/; HttpOnly"},
		{Key: "Cookie", Value: "a=1; b=2"},
		{Key: "X-Trace", Value: "abc123"},
	}
	out := redactHeaders(in)
	if in[0].Value != "Bearer topsecret" || in[1].Value != "sid=secret; Path=/; HttpOnly" {
		t.Fatalf("redactHeaders mutated its input: %+v", in)
	}
	want := []string{"Bearer ••••••", "sid=••••••; Path=/; HttpOnly", "a=••••••; b=••••••", "abc123"}
	for i, v := range want {
		if out[i].Value != v {
			t.Fatalf("out[%d] = %q, want %q", i, out[i].Value, v)
		}
	}
	if !hasSensitiveHeader(in) || hasSensitiveHeader([]kv{{Key: "X-Trace", Value: "1"}}) {
		t.Fatal("hasSensitiveHeader wrong")
	}
}

// TestTLSConnectionSettings: a self-signed server is rejected by default and
// accepted either by skipping verification or by trusting its certificate.
func TestTLSConnectionSettings(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secure"))
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the rejected handshake is expected
	defer srv.Close()

	if res := requestResult(t, &outgoing{Method: "GET", URL: srv.URL}); res.Err == "" {
		t.Fatalf("untrusted TLS = %+v, want an error", res)
	}
	if res := requestResult(t, &outgoing{Method: "GET", URL: srv.URL, TLSSkipVerify: true}); res.Status != http.StatusOK {
		t.Fatalf("skip verify = %+v", res)
	}

	ca := filepath.Join(t.TempDir(), "ca.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(ca, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if res := requestResult(t, &outgoing{Method: "GET", URL: srv.URL, TLSCACert: ca}); res.Status != http.StatusOK || res.Body != "secure" {
		t.Fatalf("custom CA = %+v", res)
	}
	if _, err := buildTLSConfig(&outgoing{TLSCACert: filepath.Join(t.TempDir(), "missing.pem")}); err == nil {
		t.Fatal("missing CA did not report an error")
	}
}

// TestConnectionAndHistorySettingsPersist: every new setting survives a
// restart, while an older store without the fields gets the safe defaults.
func TestConnectionAndHistorySettingsPersist(t *testing.T) {
	oldPath := dataPath
	dataPath = filepath.Join(t.TempDir(), "data.json")
	defer func() { dataPath = oldPath }()
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	defer func() {
		_ = os.Remove(dataPath)
		_ = os.Remove(dataPath + ".bak")
	}()

	m := newModel()
	freshTabs(m)
	m.tlsSkipVerify = true
	m.tlsCACert = "C:/certs/private.pem"
	m.proxyMode = "manual"
	m.proxyURL = "http://127.0.0.1:7897"
	m.historyKeep = 12
	m.historyBodyKiB = 64
	m.historySkipHeaders = true
	m.historySkipBody = true
	m.historyNoRedact = true
	m.persist()

	m2 := newModel()
	if !m2.tlsSkipVerify || m2.tlsCACert != "C:/certs/private.pem" {
		t.Fatalf("TLS settings = %+v", m2)
	}
	if m2.proxyMode != "manual" || m2.proxyURL != "http://127.0.0.1:7897" {
		t.Fatalf("proxy settings = %q %q", m2.proxyMode, m2.proxyURL)
	}
	if m2.historyKeep != 12 || m2.historyBodyKiB != 64 || !m2.historySkipHeaders || !m2.historySkipBody || !m2.historyNoRedact {
		t.Fatalf("history settings = %+v", m2)
	}
	if m2.historyResponseLimit() != 12 || m2.historyBodyLimit() != 64*1024 {
		t.Fatalf("limits = %d / %d", m2.historyResponseLimit(), m2.historyBodyLimit())
	}

	// old snapshots are sanitized when the store loads, before the next save
	saveStore(storeData{History: []savedRequest{{
		ID: 1, Status: 200, RespHeaders: []kv{
			{Key: "Set-Cookie", Value: "sid=secret; Path=/"},
			{Key: "X-Trace", Value: "abc"},
		},
	}}})
	old := newModel()
	if got := old.history[0].RespHeaders[0].Value; got != "sid=••••••; Path=/" {
		t.Fatalf("loaded header = %q, want redacted", got)
	}
	if got := old.history[0].RespHeaders[1].Value; got != "abc" {
		t.Fatalf("ordinary header = %q", got)
	}

	// a store from before these fields existed: zero values mean defaults
	saveStore(storeData{})
	old2 := newModel()
	if old2.historyResponseLimit() != maxHistoryResponses || old2.historyBodyLimit() != maxHistoryBody {
		t.Fatalf("defaults = %d / %d", old2.historyResponseLimit(), old2.historyBodyLimit())
	}
	if old2.proxyMode != "auto" || old2.historySkipHeaders || old2.historySkipBody || old2.historyNoRedact {
		t.Fatalf("default settings = %+v", old2)
	}
}

func TestProxyModes(t *testing.T) {
	for _, mode := range []string{"", "auto", "none"} {
		if fn, err := proxyFuncFor(mode, ""); err != nil || fn != nil {
			t.Fatalf("mode %q: fn nil = %v, err = %v", mode, fn == nil, err)
		}
	}
	if normalizeProxyMode("bogus") != "auto" || normalizeProxyMode("manual") != "manual" {
		t.Fatal("normalizeProxyMode")
	}
	fn, err := proxyFuncFor("manual", "http://127.0.0.1:7897")
	if err != nil || fn == nil {
		t.Fatalf("manual: fn nil = %v, err = %v", fn == nil, err)
	}
	req, _ := http.NewRequest("GET", "https://api.example.com/users", nil)
	u, err := fn(req)
	if err != nil || u == nil || u.Host != "127.0.0.1:7897" {
		t.Fatalf("manual proxy = %v, %v", u, err)
	}
	for _, bad := range []string{"", "not a url", "ftp://127.0.0.1:21"} {
		if _, err := proxyFuncFor("manual", bad); err == nil {
			t.Fatalf("manual %q accepted", bad)
		}
	}
}

// TestHistorySettingsShapeSnapshots: the configured window and body cap are
// applied, and turning headers/body off leaves a status-only entry.
func TestHistorySettingsShapeSnapshots(t *testing.T) {
	oldPath := dataPath
	dataPath = filepath.Join(t.TempDir(), "data.json")
	defer func() { dataPath = oldPath }()
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	defer func() {
		_ = os.Remove(dataPath)
		_ = os.Remove(dataPath + ".bak")
	}()

	m := newModel()
	freshTabs(m)
	m.historyKeep = 2
	m.historyBodyKiB = 1
	if got := m.historyBodyLimit(); got != 1024 {
		t.Fatalf("body limit = %d", got)
	}
	big := strings.Repeat("a", 2048)
	body, cut := m.capHistoryBody(big)
	if !cut || !strings.HasPrefix(body, strings.Repeat("a", 1024)) || !strings.Contains(body, "1 KiB") {
		t.Fatalf("cap = len %d cut %v", len(body), cut)
	}

	m.history = make([]savedRequest, 4)
	for i := range m.history {
		m.history[i] = savedRequest{
			ID: int64(i + 1), Status: 200, RespStatus: "200 OK", RespBody: "body",
			RespHeaders: []kv{{Key: "X-Test", Value: "1"}}, RespSize: 4,
		}
	}
	m.trimHistoryResponses()
	if m.history[0].RespBody != "body" || m.history[1].RespBody != "body" {
		t.Fatal("recent snapshots were trimmed")
	}
	if m.history[2].RespBody != "" || m.history[3].RespHeaders != nil {
		t.Fatal("old snapshots survived the configured window")
	}

	// an actual result with both storage switches off keeps only the metadata
	m.history = []savedRequest{{ID: 9}}
	m.t().histID = 9
	m.historySkipHeaders = true
	m.historySkipBody = true
	m.applyResult(0, httpResult{
		Status: 201, StatusText: "201 Created",
		Headers: []kv{{Key: "Set-Cookie", Value: "sid=secret"}},
		Body:    "secret", Size: 6,
	}, nil)
	h := m.history[0]
	if h.Status != 201 || h.RespHeaders != nil || h.RespBody != "" || h.RespSize != 6 {
		t.Fatalf("status-only snapshot = %+v", h)
	}

	// with storage on, sensitive response headers are redacted by default
	m.history = []savedRequest{{ID: 10}}
	m.t().histID = 10
	m.historySkipHeaders = false
	m.historySkipBody = false
	m.applyResult(0, httpResult{
		Status: 200, Headers: []kv{{Key: "Set-Cookie", Value: "sid=secret; Path=/"}},
		Body: "ok",
	}, nil)
	if got := m.history[0].RespHeaders[0].Value; got != "sid=••••••; Path=/" {
		t.Fatalf("stored header = %q, want redacted", got)
	}
}
