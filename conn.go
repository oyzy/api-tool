package main

// conn.go drives the 连接 debugging page: WebSocket and SSE sessions. The
// receive goroutine feeds a channel; the page drains it each paint, so the
// log itself needs no lock. The user's close is cooperative — it drops the
// connection, and the goroutine reports the end through the same channel.
import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
)

var connTypes = []string{"WebSocket", "SSE"}

// connAuthTypes are the handshake auth kinds that need no browser round trip.
// OAuth2 users can add an Authorization header instead.
var connAuthTypes = []string{"", "basic", "bearer", "apikey"}

// connProxyLabel names the proxy the next connection will use: the same modes
// the request client offers.
func connProxyLabel(mode, manual string) string {
	switch normalizeProxyMode(mode) {
	case "manual":
		if strings.TrimSpace(manual) == "" {
			return "代理：手动（未填写）"
		}
		return "代理：手动"
	case "system":
		return "代理：系统"
	case "none":
		return "代理：直连"
	}
	return "代理：自动"
}

// connEvent is one line of a session's log.
type connEvent struct {
	Dir  string // 收 | 发 | 系
	Text string
	At   string
	End  bool // the session ended with this event
}

// connConnect opens the session the page has configured. The dial and the
// receive loop run in a goroutine; every event lands on connEvents and the
// invalidator wakes a paint to drain it.
func (m *model) connConnect() {
	if m.connOn {
		return
	}
	raw := strings.TrimSpace(m.connURL)
	if raw == "" {
		m.toaster.Show("缺少地址", "请输入 ws:// 或 http:// 的地址", ui.ToastError)
		return
	}
	envs := append([]kv(nil), m.activeEnvs()...)
	o := &outgoing{
		URL:           raw,
		Envs:          envs,
		Jar:           m.jar,
		TLSSkipVerify: m.tlsSkipVerify,
		TLSCACert:     m.tlsCACert,
		ProxyMode:     m.proxyMode,
		ProxyURL:      m.proxyURL,
	}
	tlsCfg, err := buildTLSConfig(o)
	if err != nil {
		m.toaster.Show("连接设置无效", err.Error(), ui.ToastError)
		return
	}
	headers := append(authHeaders(m.connAuth, envs), m.connHeaders...)
	emit := func(dir, text string, end bool) {
		select {
		case m.connEvents <- connEvent{Dir: dir, Text: text, At: time.Now().Format("15:04:05"), End: end}:
		default: // the log is bounded; drop beyond it
		}
		if m.inv != nil {
			m.inv.Invalidate()
		}
	}
	m.connEvents = make(chan connEvent, 512)
	m.connLog = nil
	m.connOn = true
	m.invalidate()
	if m.connType == "SSE" {
		m.sseConnect(raw, o, headers, emit)
		return
	}
	m.wsConnect(raw, o, headers, tlsCfg, emit)
}

// connProxyFor resolves the proxy a connection will use; "auto" stays direct
// here and is retried through the system proxy only after a failure.
func connProxyFor(mode, manual string, target *url.URL) (*url.URL, error) {
	if strings.TrimSpace(mode) == "" || normalizeProxyMode(mode) == "auto" {
		// the HTTP client's default transport honours the environment proxy,
		// so the WebSocket path does too (with Go's loopback bypass)
		return http.ProxyFromEnvironment(&http.Request{URL: target})
	}
	fn, err := proxyFuncFor(mode, manual)
	if err != nil || fn == nil {
		return nil, err
	}
	return fn(&http.Request{URL: target})
}

// wsConnect dials and then reads. connWS is written here (once, before any
// user send can happen — the UI enables 发送 on connOn, which only the page
// sets after this returns) and read by the window thread, guarded lightly.
func (m *model) wsConnect(raw string, o *outgoing, headers []kv, tlsCfg *tls.Config, emit func(dir, text string, end bool)) {
	switch {
	case strings.HasPrefix(raw, "http://"):
		raw = "ws://" + raw[len("http://"):]
	case strings.HasPrefix(raw, "https://"):
		raw = "wss://" + raw[len("https://"):]
	case !strings.Contains(raw, "://"):
		raw = "ws://" + raw
	}
	emit("系", "正在连接 "+raw, false)
	go func() {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			emit("系", "地址无效："+raw, true)
			return
		}
		hdr := make(http.Header, len(headers)+1)
		for _, h := range headers {
			if h.Disabled {
				continue
			}
			k := substituteVars(h.Key, o.Envs)
			if k == "" {
				continue
			}
			hdr.Set(k, substituteVars(h.Value, o.Envs))
		}
		if m.jar != nil {
			cookieURL := *u
			switch cookieURL.Scheme {
			case "wss":
				cookieURL.Scheme = "https"
			case "ws":
				cookieURL.Scheme = "http"
			}
			var cookies []string
			for _, c := range m.jar.cookies(&cookieURL) {
				cookies = append(cookies, c.Name+"="+c.Value)
			}
			if len(cookies) > 0 {
				hdr.Set("Cookie", strings.Join(cookies, "; "))
			}
		}
		proxy, perr := connProxyFor(o.ProxyMode, o.ProxyURL, u)
		if perr != nil {
			emit("系", "连接失败："+perr.Error(), true)
			return
		}
		cfg := wsDialConfig{tlsConfig: tlsCfg, proxy: proxy, headers: hdr, timeout: 30 * time.Second}
		ws, err := wsDialWith(raw, cfg)
		if err != nil && (o.ProxyMode == "" || o.ProxyMode == "auto") && retryViaSystemProxy(err, u) {
			if sp := systemProxyURL(); sp != nil {
				emit("系", "直连失败，改用系统代理重试…", false)
				cfg.proxy = sp
				ws, err = wsDialWith(raw, cfg)
			}
		}
		if err != nil {
			emit("系", "连接失败："+err.Error(), true)
			return
		}
		m.connWSMu.Lock()
		m.connWS = ws
		m.connWSMu.Unlock()
		emit("系", "已连接（WebSocket）", false)
		ws.readLoop(emit)
	}()
}

// sseConnect opens a text/event-stream session and parses it to the end.
func (m *model) sseConnect(raw string, o *outgoing, headers []kv, emit func(dir, text string, end bool)) {
	ctx, cancel := context.WithCancel(context.Background())
	m.connCancel = cancel
	go func() {
		u, _ := url.Parse(raw)
		resp, err := sseOpen(ctx, o, headers, nil)
		if err != nil && (o.ProxyMode == "" || o.ProxyMode == "auto") && retryViaSystemProxy(err, u) {
			if sp := systemProxyURL(); sp != nil {
				emit("系", "直连失败，改用系统代理重试…", false)
				resp, err = sseOpen(ctx, o, headers, sp)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				emit("系", "连接关闭（已停止）", true)
				return
			}
			emit("系", "连接失败："+err.Error(), true)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			emit("系", fmt.Sprintf("连接失败：HTTP %d", resp.StatusCode), true)
			return
		}
		emit("系", "已连接（SSE）", false)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
		var data []string
		name := ""
		flush := func() {
			if len(data) == 0 {
				data, name = nil, ""
				return
			}
			text := strings.Join(data, "\n")
			if name != "" && name != "message" {
				text = "[" + name + "] " + text
			}
			emit("收", text, false)
			data, name = nil, ""
		}
		for sc.Scan() {
			select {
			case <-ctx.Done():
				emit("系", "连接关闭（已停止）", true)
				return
			default:
			}
			line := sc.Text()
			switch {
			case line == "":
				flush()
			case strings.HasPrefix(line, ":"): // a comment
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimPrefix(line[5:], " "))
			case strings.HasPrefix(line, "event:"):
				name = strings.TrimPrefix(line[6:], " ")
			}
		}
		if err := sc.Err(); err != nil && ctx.Err() == nil {
			emit("系", "连接关闭："+err.Error(), true)
			return
		}
		emit("系", "连接关闭（服务器断开）", true)
	}()
}

// sseOpen issues the stream request with the connection settings, auth and
// extra headers. proxy overrides the configured mode for the system-proxy
// retry; the client's total timeout is cleared because the stream is long-lived.
func sseOpen(ctx context.Context, o *outgoing, headers []kv, proxy *url.URL) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	for _, h := range headers {
		if h.Disabled {
			continue
		}
		k := substituteVars(h.Key, o.Envs)
		if k == "" {
			continue
		}
		req.Header.Set(k, substituteVars(h.Value, o.Envs))
	}
	cfg := *o
	if proxy != nil {
		cfg.ProxyMode = "manual"
		cfg.ProxyURL = proxy.String()
	}
	client, err := newHTTPClient(&cfg, cfg.ProxyMode)
	if err != nil {
		return nil, err
	}
	client.Timeout = 0
	return client.Do(req)
}

// connSend pushes the draft over the WebSocket.
func (m *model) connSend() {
	text := m.connDraft
	if strings.TrimSpace(text) == "" {
		return
	}
	m.connWSMu.Lock()
	ws := m.connWS
	m.connWSMu.Unlock()
	if ws == nil {
		return
	}
	if err := ws.sendText(text); err != nil {
		m.toaster.Show("发送失败", err.Error(), ui.ToastError)
		return
	}
	m.connLog = append(m.connLog, connEvent{Dir: "发", Text: text, At: time.Now().Format("15:04:05")})
	m.connDraft = ""
}

// connClose stops the session: the connection drops (the read loop reports
// the end) and the SSE context cancels.
func (m *model) connClose() {
	m.connWSMu.Lock()
	ws := m.connWS
	m.connWS = nil
	m.connWSMu.Unlock()
	if ws != nil {
		ws.close()
	}
	if m.connCancel != nil {
		cancel := m.connCancel
		m.connCancel = nil
		cancel()
	}
	m.connOn = false
}

// drainConnEvents moves the receive goroutine's events into the visible log;
// the page runs it every paint. Only the window thread appends to connLog.
func (m *model) drainConnEvents() {
	for {
		select {
		case ev, ok := <-m.connEvents:
			if !ok {
				return
			}
			m.connLog = append(m.connLog, ev)
			if len(m.connLog) > 500 {
				m.connLog = m.connLog[1:]
			}
			if ev.End {
				m.connOn = false
			}
		default:
			return
		}
	}
}
