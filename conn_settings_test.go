package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestWSConnSettings: the handshake carries the auth and extra headers, and
// wss honours the TLS trust setting (self-signed fails until 跳过校验 is on).
func TestWSConnSettings(t *testing.T) {
	seen := make(chan string, 4)
	srv := wsEchoServerTLS(t, false, func(r *http.Request) bool {
		seen <- r.Header.Get("Authorization") + "|" + r.Header.Get("X-Test")
		return r.Header.Get("Authorization") == "Bearer test-token" && r.Header.Get("X-Test") == "yes"
	})
	defer srv.Close()
	m := newModel()
	freshTabs(m)
	m.connType = "WebSocket"
	m.connURL = "wss" + strings.TrimPrefix(srv.URL, "https") + "/echo"
	m.connAuth = authConfig{Type: "bearer", Token: "test-token"}
	m.connHeaders = []kv{{Key: "X-Test", Value: "yes"}}

	m.tlsSkipVerify = false
	m.connConnect()
	waitConnLog(m, func(e connEvent) bool { return e.Dir == "系" && e.End }, 3*time.Second)
	if m.connOn {
		t.Fatal("self-signed TLS should fail without 跳过证书校验")
	}

	m.tlsSkipVerify = true
	m.connConnect()
	log := waitConnLog(m, func(e connEvent) bool {
		return e.Dir == "系" && strings.Contains(e.Text, "已连接")
	}, 3*time.Second)
	if !strings.Contains(log[len(log)-1].Text, "已连接") {
		t.Fatalf("TLS connect failed: %+v", log)
	}
	select {
	case got := <-seen:
		if got != "Bearer test-token|yes" {
			t.Fatalf("handshake headers = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("server never saw the handshake headers")
	}
	m.connClose()
}

// TestWSConnProxy: a manual HTTP proxy is used for the CONNECT tunnel.
func TestWSConnProxy(t *testing.T) {
	srv := wsEchoServer(t, false)
	defer srv.Close()
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
			return
		}
		dest, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		client, _, err := hj.Hijack()
		if err != nil {
			dest.Close()
			return
		}
		proxied.Add(1)
		_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { _, _ = io.Copy(dest, client); dest.Close() }()
		_, _ = io.Copy(client, dest)
		client.Close()
	}))
	defer proxy.Close()

	m := newModel()
	freshTabs(m)
	m.connType = "WebSocket"
	m.connURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/echo"
	m.proxyMode = "manual"
	m.proxyURL = proxy.URL
	m.connConnect()
	log := waitConnLog(m, func(e connEvent) bool {
		return e.Dir == "系" && strings.Contains(e.Text, "已连接")
	}, 3*time.Second)
	if !strings.Contains(log[len(log)-1].Text, "已连接") {
		t.Fatalf("proxy connect failed: %+v", log)
	}
	if proxied.Load() == 0 {
		t.Fatal("the proxy was not used")
	}
	m.connClose()
}

// TestSSEConnHeaders: the stream request carries the same auth and headers.
func TestSSEConnHeaders(t *testing.T) {
	seen := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization") + "|" + r.Header.Get("X-Test")
		if r.Header.Get("Authorization") != "Bearer sse-token" || r.Header.Get("X-Test") != "yes" {
			http.Error(w, "bad headers", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: ready\n\n")
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()
	m := newModel()
	freshTabs(m)
	m.connType = "SSE"
	m.connURL = srv.URL + "/events"
	m.connAuth = authConfig{Type: "bearer", Token: "sse-token"}
	m.connHeaders = []kv{{Key: "X-Test", Value: "yes"}}
	m.connConnect()
	log := waitConnLog(m, func(e connEvent) bool { return e.Dir == "收" && strings.Contains(e.Text, "ready") }, 3*time.Second)
	got := ""
	for _, e := range log {
		if e.Dir == "收" && strings.Contains(e.Text, "ready") {
			got = "ready"
		}
	}
	if got == "" {
		t.Fatalf("no SSE event: %+v", log)
	}
	select {
	case headers := <-seen:
		if headers != "Bearer sse-token|yes" {
			t.Fatalf("SSE headers = %q", headers)
		}
	case <-time.After(time.Second):
		t.Fatal("server never saw the SSE headers")
	}
}
