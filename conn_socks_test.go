package main

import (
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// startSocks5Proxy accepts no-auth CONNECT requests and tunnels them; it is
// enough to exercise the client's RFC 1928 handshake.
func startSocks5Proxy(t *testing.T, hits *atomic.Int32) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var head [2]byte
				if _, err := io.ReadFull(c, head[:]); err != nil || head[0] != 5 {
					return
				}
				methods := make([]byte, head[1])
				if _, err := io.ReadFull(c, methods); err != nil {
					return
				}
				if _, err := c.Write([]byte{5, 0}); err != nil {
					return
				}
				var req [4]byte
				if _, err := io.ReadFull(c, req[:]); err != nil || req[1] != 1 {
					return
				}
				var host string
				switch req[3] {
				case 1:
					var ip [4]byte
					if _, err := io.ReadFull(c, ip[:]); err != nil {
						return
					}
					host = net.IP(ip[:]).String()
				case 3:
					var n [1]byte
					if _, err := io.ReadFull(c, n[:]); err != nil {
						return
					}
					name := make([]byte, n[0])
					if _, err := io.ReadFull(c, name); err != nil {
						return
					}
					host = string(name)
				case 4:
					var ip [16]byte
					if _, err := io.ReadFull(c, ip[:]); err != nil {
						return
					}
					host = net.IP(ip[:]).String()
				default:
					return
				}
				var portBytes [2]byte
				if _, err := io.ReadFull(c, portBytes[:]); err != nil {
					return
				}
				port := int(portBytes[0])<<8 | int(portBytes[1])
				dest, err := net.Dial("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
				if err != nil {
					_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				hits.Add(1)
				if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
					dest.Close()
					return
				}
				go func() { _, _ = io.Copy(dest, c); dest.Close() }()
				_, _ = io.Copy(c, dest)
			}(conn)
		}
	}()
	return ln.Addr().String(), func() { ln.Close() }
}

// TestWSConnSocks5Proxy: the same handshake works through a SOCKS5 tunnel.
func TestWSConnSocks5Proxy(t *testing.T) {
	srv := wsEchoServer(t, false)
	defer srv.Close()
	var hits atomic.Int32
	addr, closeProxy := startSocks5Proxy(t, &hits)
	defer closeProxy()
	m := newModel()
	freshTabs(m)
	m.connType = "WebSocket"
	m.connURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/echo"
	m.proxyMode = "manual"
	m.proxyURL = "socks5://" + addr
	m.connConnect()
	log := waitConnLog(m, func(e connEvent) bool {
		return e.Dir == "系" && strings.Contains(e.Text, "已连接")
	}, 3*time.Second)
	if !strings.Contains(log[len(log)-1].Text, "已连接") {
		t.Fatalf("SOCKS5 connect failed: %+v", log)
	}
	if hits.Load() == 0 {
		t.Fatal("the SOCKS5 proxy was not used")
	}
	m.connClose()
}
