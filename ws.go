package main

// ws.go is a minimal RFC 6455 WebSocket client: the upgrade handshake, text
// frames with client-side masking, ping/pong and close handling — enough to
// debug an endpoint, not a general-purpose client library.
import (
	"bufio"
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
	"strings"
	"sync"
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

// wsDial performs the upgrade handshake over ws:// or wss:// (http(s) accepted
// and mapped), returning the connection with the handshake bytes buffered.
func wsDial(raw string) (*wsConn, error) {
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
	var conn net.Conn
	if secure {
		conn, err = tls.Dial("tcp", addr, &tls.Config{ServerName: u.Hostname()})
	} else {
		conn, err = net.Dial("tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	req := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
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
	return &wsConn{conn: conn, r: br}, nil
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
