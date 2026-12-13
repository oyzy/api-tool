package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// wsEchoServer starts a minimal WebSocket echo endpoint: the upgrade
// handshake, then it echoes text frames, optionally pings first, and answers
// the client's close.
func wsEchoServer(t *testing.T, ping bool) *httptest.Server {
	return httptest.NewServer(wsEchoHandler(ping, nil))
}

// wsEchoServerTLS is the same echo endpoint behind a self-signed certificate.
func wsEchoServerTLS(t *testing.T, ping bool, check func(*http.Request) bool) *httptest.Server {
	return httptest.NewTLSServer(wsEchoHandler(ping, check))
}

// wsEchoHandler is the upgrade + echo loop; check, when set, runs before the
// upgrade so a test can assert the handshake's headers.
func wsEchoHandler(ping bool, check func(*http.Request) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if check != nil && !check(r) {
			http.Error(w, "bad handshake headers", 401)
			return
		}
		key := r.Header.Get("Sec-WebSocket-Key")
		if key == "" || r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "not a websocket handshake", 400)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", 500)
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		accept := base64.StdEncoding.EncodeToString(wsSHA1(key + wsGUID))
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n" +
			"Connection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n"
		if _, err := conn.Write([]byte(resp)); err != nil {
			return
		}
		rw.Writer.Flush()
		if ping {
			if err := writeWSFrame(rw.Writer, 0x9, []byte("hi"), false); err == nil {
				rw.Writer.Flush()
			}
		}
		for {
			fin, op, payload, err := readWSFrame(rw.Reader)
			if err != nil {
				return
			}
			switch op {
			case 0x8: // the client's close: answer it and end
				_ = writeWSFrame(rw.Writer, 0x8, nil, false)
				rw.Writer.Flush()
				return
			case 0x9:
				_ = writeWSFrame(rw.Writer, 0xA, payload, false)
				rw.Writer.Flush()
			case 0x1:
				_ = writeWSFrame(rw.Writer, 0x1, payload, false)
				rw.Writer.Flush()
			}
			_ = fin
		}
	}
}

// waitConnLog drains the session events until want matches an entry or the
// deadline passes; it returns the log at that moment.
func waitConnLog(m *model, want func(connEvent) bool, timeout time.Duration) []connEvent {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		m.drainConnEvents()
		for _, e := range m.connLog {
			if want(e) {
				return m.connLog
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return m.connLog
}

// TestWSConn: the client completes the handshake, answers the server's ping,
// echoes through a send, and ends the session cleanly.
func TestWSConn(t *testing.T) {
	srv := wsEchoServer(t, true)
	defer srv.Close()
	m := newModel()
	freshTabs(m)
	m.connType = "WebSocket"
	m.connURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/echo"
	m.connConnect()

	log := waitConnLog(m, func(e connEvent) bool { return e.Dir == "系" && strings.Contains(e.Text, "已连接") }, 3*time.Second)
	if len(log) == 0 {
		t.Fatal("no session log: the handshake never completed")
	}
	m.connDraft = "你好"
	m.connSend()
	log = waitConnLog(m, func(e connEvent) bool { return e.Dir == "收" && strings.Contains(e.Text, "你好") }, 3*time.Second)
	var sent, recv bool
	for _, e := range log {
		if e.Dir == "发" && e.Text == "你好" {
			sent = true
		}
		if e.Dir == "收" && strings.Contains(e.Text, "你好") {
			recv = true
		}
	}
	if !sent || !recv {
		t.Fatalf("sent=%v recv=%v, log=%+v", sent, recv, log)
	}
	m.connClose()
	deadline := time.Now().Add(2 * time.Second)
	for m.connOn && time.Now().Before(deadline) {
		m.drainConnEvents()
		time.Sleep(10 * time.Millisecond)
	}
	if m.connOn {
		t.Fatal("session still on after close")
	}
}

// TestSSEConn: the client parses data and named events and reports the end
// when the server closes the stream.
func TestSSEConn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			http.Error(w, "want SSE", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		f := w.(http.Flusher)
		fmt.Fprint(w, "data: one\n\n")
		f.Flush()
		fmt.Fprint(w, "event: tick\ndata: two\n\n")
		f.Flush()
		time.Sleep(150 * time.Millisecond)
		fmt.Fprint(w, "data: three\n\n")
		f.Flush()
	}))
	defer srv.Close()
	m := newModel()
	freshTabs(m)
	m.connType = "SSE"
	m.connURL = srv.URL + "/events"
	m.connConnect()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.drainConnEvents()
		if !m.connOn {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var one, tick, three, ended bool
	for _, e := range m.connLog {
		switch {
		case e.Dir == "收" && strings.Contains(e.Text, "one"):
			one = true
		case e.Dir == "收" && strings.Contains(e.Text, "[tick]") && strings.Contains(e.Text, "two"):
			tick = true
		case e.Dir == "收" && strings.Contains(e.Text, "three"):
			three = true
		case e.Dir == "系" && e.End:
			ended = true
		}
	}
	if !one || !tick || !three || !ended {
		t.Fatalf("one=%v tick=%v three=%v ended=%v, log=%+v", one, tick, three, ended, m.connLog)
	}
	if m.connOn {
		t.Fatal("session still on after the stream ended")
	}
}
