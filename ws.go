package main

// ws.go is a minimal RFC 6455 WebSocket client: the upgrade handshake, text
// frames with client-side masking, ping/pong and close handling — enough to
// debug an endpoint, not a general-purpose client library.
import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// wsMaxPayload caps one frame: a hostile peer cannot exhaust memory.
const wsMaxPayload = 16 << 20

// wsConn is one open WebSocket session. Reads run on the session goroutine;
// writes come from both it (pongs) and the window thread (sends), so they
// serialize on wmu.
type wsConn struct {
	conn net.Conn
	r    *bufio.Reader
	wmu  sync.Mutex
}

// wsDialConfig carries the handshake's network and header settings.
type wsDialConfig struct {
	tlsConfig *tls.Config   // nil keeps the platform defaults
	proxy     *url.URL      // nil dials directly
	headers   http.Header   // extra handshake headers (auth included)
	timeout   time.Duration // dial/handshake budget; 0 = 30s
}

// wsDial performs the upgrade with the platform defaults: direct, default TLS,
// no extra headers.
func wsDial(raw string) (*wsConn, error) {
	return wsDialWith(raw, wsDialConfig{})
}

// wsDialWith performs the upgrade handshake over ws:// or wss:// (http(s)
// accepted and mapped), optionally through an HTTP(S) or SOCKS5 proxy and with
// the caller's TLS configuration and headers.
func wsDialWith(raw string, cfg wsDialConfig) (*wsConn, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("地址无效: %s", raw)
	}
	secure := u.Scheme == "wss" || u.Scheme == "https"
	addr := u.Host
	if u.Port() == "" {
		if secure {
			addr += ":443"
		} else {
			addr += ":80"
		}
	}
	timeout := cfg.timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var conn net.Conn
	if cfg.proxy != nil {
		conn, err = dialProxy(ctx, dialer, cfg.proxy, addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	if secure {
		tlsCfg := &tls.Config{}
		if cfg.tlsConfig != nil {
			tlsCfg = cfg.tlsConfig.Clone()
		}
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = u.Hostname()
		}
		tc := tls.Client(conn, tlsCfg)
		_ = tc.SetDeadline(time.Now().Add(timeout))
		if err := tc.Handshake(); err != nil {
			conn.Close()
			return nil, err
		}
		_ = tc.SetDeadline(time.Time{})
		conn = tc
	}

	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	hdr := make(http.Header, len(cfg.headers)+4)
	for k, vs := range cfg.headers {
		for _, v := range vs {
			hdr.Add(k, v)
		}
	}
	hdr.Set("Upgrade", "websocket")
	hdr.Set("Connection", "Upgrade")
	hdr.Set("Sec-WebSocket-Key", key)
	hdr.Set("Sec-WebSocket-Version", "13")
	host := u.Host
	if custom := hdr.Get("Host"); custom != "" {
		host = custom
		hdr.Del("Host")
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	req := &http.Request{
		Method:     http.MethodGet,
		URL:        &url.URL{Path: path, RawQuery: u.RawQuery},
		Host:       host,
		Header:     hdr,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return nil, fmt.Errorf("握手失败：HTTP %d（这里不是 WebSocket 端点？）", resp.StatusCode)
	}
	want := base64.StdEncoding.EncodeToString(wsSHA1(key + wsGUID))
	if resp.Header.Get("Sec-WebSocket-Accept") != want {
		conn.Close()
		return nil, errors.New("握手校验失败（Sec-WebSocket-Accept 不匹配）")
	}
	_ = conn.SetDeadline(time.Time{})
	return &wsConn{conn: conn, r: br}, nil
}

// dialProxy opens the tunnel to addr. HTTP(S) proxies use CONNECT; SOCKS5
// resolves the target at the proxy (socks5h style), which is also correct for
// plain socks5 when the target is a name.
func dialProxy(ctx context.Context, dialer *net.Dialer, proxy *url.URL, addr string) (net.Conn, error) {
	host := proxy.Hostname()
	if host == "" {
		return nil, fmt.Errorf("代理地址无效")
	}
	port := proxy.Port()
	if port == "" {
		switch strings.ToLower(proxy.Scheme) {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	switch strings.ToLower(proxy.Scheme) {
	case "http", "https":
		if strings.EqualFold(proxy.Scheme, "https") {
			tc := tls.Client(conn, &tls.Config{ServerName: host})
			if err := tc.HandshakeContext(ctx); err != nil {
				conn.Close()
				return nil, err
			}
			conn = tc
		}
		conn, err = httpConnect(conn, proxy, addr)
	case "socks5", "socks5h":
		conn, err = socks5Connect(conn, proxy, addr)
	default:
		conn.Close()
		return nil, fmt.Errorf("不支持的代理协议: %s", proxy.Scheme)
	}
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func httpConnect(conn net.Conn, proxy *url.URL, addr string) (net.Conn, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", addr, addr)
	if u := proxy.User; u != nil {
		pass, _ := u.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(u.Username() + ":" + pass))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, fmt.Errorf("代理连接失败：HTTP %d", resp.StatusCode)
	}
	return &bufferedConn{Conn: conn, r: br}, nil
}

// bufferedConn keeps the bytes bufio already read (the end of a proxy reply)
// available to the next reader.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// socks5Connect performs the RFC 1928 handshake, with RFC 1929 username and
// password authentication when the proxy URL carries credentials.
func socks5Connect(conn net.Conn, proxy *url.URL, addr string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("目标地址无效: %s", addr)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 {
		conn.Close()
		return nil, fmt.Errorf("目标端口无效: %s", portText)
	}
	methods := []byte{0}
	if proxy.User != nil {
		methods = append(methods, 2)
	}
	greeting := append([]byte{5, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		conn.Close()
		return nil, err
	}
	var head [2]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		conn.Close()
		return nil, err
	}
	if head[0] != 5 {
		conn.Close()
		return nil, errors.New("SOCKS5 代理版本不匹配")
	}
	switch head[1] {
	case 0:
	case 2:
		user := proxy.User.Username()
		pass, _ := proxy.User.Password()
		auth := []byte{1, byte(len(user))}
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := conn.Write(auth); err != nil {
			conn.Close()
			return nil, err
		}
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			conn.Close()
			return nil, err
		}
		if head[1] != 0 {
			conn.Close()
			return nil, errors.New("SOCKS5 代理认证失败")
		}
	default:
		conn.Close()
		return nil, errors.New("SOCKS5 代理不接受无认证或用户名密码认证")
	}
	req := []byte{5, 1, 0} // CONNECT
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 1)
			req = append(req, v4...)
		} else {
			req = append(req, 4)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			conn.Close()
			return nil, errors.New("目标主机名过长")
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, err
	}
	var reply [4]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		conn.Close()
		return nil, err
	}
	if reply[0] != 5 || reply[1] != 0 {
		conn.Close()
		return nil, fmt.Errorf("SOCKS5 连接失败：代码 %d", reply[1])
	}
	switch reply[3] {
	case 1:
		if _, err := io.CopyN(io.Discard, conn, 4); err != nil {
			conn.Close()
			return nil, err
		}
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(conn, n[:]); err != nil {
			conn.Close()
			return nil, err
		}
		if _, err := io.CopyN(io.Discard, conn, int64(n[0])); err != nil {
			conn.Close()
			return nil, err
		}
	case 4:
		if _, err := io.CopyN(io.Discard, conn, 16); err != nil {
			conn.Close()
			return nil, err
		}
	default:
		conn.Close()
		return nil, errors.New("SOCKS5 代理返回了未知地址类型")
	}
	if _, err := io.CopyN(io.Discard, conn, 2); err != nil { // bound port
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func wsSHA1(s string) []byte {
	h := sha1.Sum([]byte(s))
	return h[:]
}

// sendText sends one text frame (masked, as a client must).
func (c *wsConn) sendText(text string) error {
	return c.writeFrame(0x1, []byte(text), true)
}

// close sends a close frame best-effort and drops the connection; the read
// loop then ends and logs it.
func (c *wsConn) close() {
	_ = c.writeFrame(0x8, nil, true)
	c.conn.Close()
}

func (c *wsConn) writeFrame(opcode byte, payload []byte, mask bool) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return writeWSFrame(c.conn, opcode, payload, mask)
}

// writeWSFrame writes one frame; a client masks, a server does not.
func writeWSFrame(w io.Writer, opcode byte, payload []byte, mask bool) error {
	head := []byte{0x80 | opcode}
	b1 := byte(0)
	if mask {
		b1 |= 0x80
	}
	switch n := len(payload); {
	case n < 126:
		b1 |= byte(n)
		head = append(head, b1)
	case n <= 0xFFFF:
		b1 |= 126
		head = append(head, b1)
		head = binary.BigEndian.AppendUint16(head, uint16(n))
	default:
		b1 |= 127
		head = append(head, b1)
		head = binary.BigEndian.AppendUint64(head, uint64(n))
	}
	if mask {
		var key [4]byte
		_, _ = rand.Read(key[:])
		head = append(head, key[:]...)
		masked := make([]byte, len(payload))
		for i, b := range payload {
			masked[i] = b ^ key[i%4]
		}
		payload = masked
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}
	_, err := w.Write(payload)
	return err
}

// readLoop reports every incoming message through ev and answers pings; it
// returns when the peer closes, a frame errors, or a close frame arrives —
// always having emitted the closing 系统 event.
func (c *wsConn) readLoop(ev func(dir, text string, end bool)) {
	var acc []byte
	var accOp byte
	for {
		fin, op, payload, err := readWSFrame(c.r)
		if err != nil {
			c.conn.Close()
			ev("系", "连接关闭："+err.Error(), true)
			return
		}
		switch op {
		case 0x9: // ping → pong
			_ = c.writeFrame(0xA, payload, true)
			continue
		case 0xA: // pong
			continue
		case 0x8: // close
			code := ""
			if len(payload) >= 2 {
				code = fmt.Sprintf("（%d）", binary.BigEndian.Uint16(payload[:2]))
			}
			_ = c.writeFrame(0x8, nil, true)
			c.conn.Close()
			ev("系", "连接关闭"+code, true)
			return
		case 0x0, 0x1, 0x2: // continuation or data
			if op != 0x0 {
				accOp = op
			}
			acc = append(acc, payload...)
			if !fin {
				continue
			}
			if accOp == 0x2 {
				ev("收", fmt.Sprintf("（二进制 %d 字节）", len(acc)), false)
			} else {
				ev("收", string(acc), false)
			}
			acc = nil
		}
	}
}

// readWSFrame reads one frame off any reader (the session's buffered
// connection, or a test server's).
func readWSFrame(r *bufio.Reader) (fin bool, op byte, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(r, h[:]); err != nil {
		return
	}
	fin = h[0]&0x80 != 0
	op = h[0] & 0x0f
	masked := h[1]&0x80 != 0
	n := int64(h[1] & 0x7f)
	switch n {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(r, ext[:]); err != nil {
			return
		}
		n = int64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(r, ext[:]); err != nil {
			return
		}
		n = int64(binary.BigEndian.Uint64(ext[:]))
	}
	if n < 0 || n > wsMaxPayload {
		err = errors.New("帧过大")
		return
	}
	var key [4]byte
	if masked {
		if _, err = io.ReadFull(r, key[:]); err != nil {
			return
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return
	}
	if masked {
		for i := range payload {
			payload[i] ^= key[i%4]
		}
	}
	return
}
