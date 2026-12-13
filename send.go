package main

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"
)

const (
	maxTreeBytes = 10 << 20 // responses past this skip the JSON tree
	maxTextLines = 2000     // text-view lines shown before truncation

	maxHistoryBody      = 128 << 10 // response bytes kept per history entry
	maxHistoryResponses = 50        // newest entries that keep a response
)

// buildOutgoing snapshots the current request for a send or code generation.
func (m *model) buildOutgoing() *outgoing {
	envs := append([]kv(nil), m.activeEnvs()...)
	// the panel's own choice wins; 无 inherits the entry's folder auth
	auth := m.requestAuth(m.t().auth, m.activeGroup())
	headers := authHeaders(auth, envs) // the auth panel's headers, before the user's own
	headers = append(headers, append([]kv(nil), m.t().headers...)...)
	bodyType, body := m.t().bodyType, m.t().body
	if bodyType == "graphql" {
		// the wire sees a plain JSON body; the client then substitutes
		// {{vars}} inside the composed JSON like any other
		bodyType, body = "json", composeGraphQL(m.t().gqlQuery, m.t().gqlVars)
	}
	return &outgoing{
		Method:          m.t().method,
		URL:             m.t().url,
		Params:          append([]kv(nil), m.t().params...),
		Headers:         headers,
		BodyType:        bodyType,
		Body:            body,
		FormFields:      append([]formField(nil), m.t().formFields...),
		Envs:            envs,
		FollowRedirects: m.t().followRedirects,
		TimeoutSec:      m.timeoutSec,
		Jar:             m.jar,
		TLSSkipVerify:   m.tlsSkipVerify,
		TLSCACert:       m.tlsCACert,
		ProxyMode:       m.proxyMode,
		ProxyURL:        m.proxyURL,
		OAuth:           oauthSettingsOf(auth, envs),
	}
}

func (m *model) send() {
	if strings.TrimSpace(m.t().url) == "" {
		m.toaster.Show("缺少 URL", "请输入请求地址", ui.ToastError)
		return
	}
	m.t().sendKey = m.buildOutgoing()
	m.t().sending = true
	m.t().resp = nil
	m.t().respLines = nil
	m.t().respMeta = ""

	m.historySeq++
	entry := m.t().toSaved(m.t().method + " " + m.t().url)
	// the history entry records the auth actually sent, so replaying it later
	// does not depend on the folder it came from
	entry.Auth = m.requestAuth(m.t().auth, m.activeGroup())
	entry.ID = m.historySeq
	entry.Time = time.Now().Format("2006-01-02 15:04:05")
	m.history = append([]savedRequest{entry}, m.history...)
	m.t().histID = entry.ID
	// keep the visible list at least as long as the snapshot window, so a
	// larger snapshot setting is not silently cut by the list cap
	if limit := max(200, m.historyResponseLimit()); len(m.history) > limit {
		m.history = m.history[:limit]
	}
	m.trimHistoryResponses()
	m.rebuildHistRows()
	m.persist()
}

// historyResponseLimit is the number of newest entries that keep a response
// snapshot; 0 in the store means the default 50, and the dialog's maximum is
// enforced here too so a hand-edited store cannot grow it without bound.
func (m *model) historyResponseLimit() int {
	if m.historyKeep <= 0 {
		return maxHistoryResponses
	}
	return min(m.historyKeep, 500)
}

// historyBodyLimit is the per-entry body cap in bytes; 0 means the default
// 128 KiB, and the dialog's maximum is 10 MiB.
func (m *model) historyBodyLimit() int {
	if m.historyBodyKiB <= 0 {
		return maxHistoryBody
	}
	return min(m.historyBodyKiB, 10240) * 1024
}

// trimHistoryResponses drops the snapshots of entries past the configured
// window: rewriting the store after every send stays small, and the recent
// history — the part one actually reopens — keeps its responses.
func (m *model) trimHistoryResponses() {
	for i := m.historyResponseLimit(); i < len(m.history); i++ {
		h := &m.history[i]
		h.RespStatus = ""
		h.RespHeaders = nil
		h.RespBody = ""
		h.RespSize = 0
		h.RespErr = ""
		h.RespTruncated = false
	}
}

// capHistoryBody bounds the body a history entry keeps at the default limit;
// tests and older callers use it directly.
func capHistoryBody(body string) (string, bool) {
	return capHistoryBodyAt(body, maxHistoryBody)
}

// capHistoryBodyAt bounds a body at limit bytes. A cut inside a rune is pulled
// back to the rune's start so the stored text stays valid UTF-8.
func capHistoryBodyAt(body string, limit int) (string, bool) {
	if limit < 1 || len(body) <= limit {
		return body, false
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	return body[:cut] + fmt.Sprintf("\n…（历史仅保留响应前 %d KiB，完整响应请重新发送）", limit/1024), true
}

// capHistoryBody applies the configured body cap.
func (m *model) capHistoryBody(body string) (string, bool) {
	return capHistoryBodyAt(body, m.historyBodyLimit())
}

// applyResult stores a finished send in the tab that started it: the request
// may have been sent from a tab the user has since left, and its response
// waits there for when they come back.
func (m *model) applyResult(i int, r httpResult, err error) {
	if i < 0 || i >= len(m.tabs) {
		return
	}
	t := m.tabs[i]
	t.sending = false
	if err != nil && r.Err == "" {
		r.Err = err.Error()
	}
	t.resp = &r
	if r.Err != "" {
		t.respLines = []string{r.Err}
		t.respMeta = ""
	} else if r.Body == "" {
		t.respLines = []string{"(空响应体)"}
		t.respMeta = fmt.Sprintf("%d ms · %s", r.Elapsed.Milliseconds(), formatSize(r.Size))
	} else {
		t.respLines = cappedLines(r.Body, maxTextLines)
		t.respMeta = fmt.Sprintf("%d ms · %s", r.Elapsed.Milliseconds(), formatSize(r.Size))
	}
	// the JSON tree is the expensive view: past a size cap the response falls
	// back to the text view, and the text view itself shows a bounded number
	// of lines (复制响应体 always carries the full body).
	// the response lands in the history entry this tab created: the chips on
	// the row plus the snapshot reopening it shows
	if t.histID != 0 {
		for hi := range m.history {
			if m.history[hi].ID == t.histID {
				var body string
				var truncated bool
				if !m.historySkipBody {
					body, truncated = m.capHistoryBody(r.Body)
				}
				var headers []kv
				if !m.historySkipHeaders {
					headers = append([]kv(nil), r.Headers...)
					if !m.historyNoRedact {
						headers = redactHeaders(headers)
					}
				}
				h := &m.history[hi]
				h.Status = r.Status
				h.Ms = r.Elapsed.Milliseconds()
				h.RespStatus = r.StatusText
				h.RespHeaders = headers
				h.RespBody = body
				h.RespSize = r.Size
				h.RespErr = r.Err
				h.RespTruncated = truncated
				m.rebuildHistRows()
				m.persist()
				break
			}
		}
	}
	checked := runAssertions(t.assertions, m.activeEnvs(), &r)
	m.applyExtractedVars(extractVars(t.assertions, r.Body))
	// keep the last few responses (with their own assertion results) around
	// for comparing runs
	t.respHistory = append(t.respHistory, respRun{res: r, asserts: checked})
	if len(t.respHistory) > 5 {
		t.respHistory = t.respHistory[len(t.respHistory)-5:]
	}
	t.respHistIdx = len(t.respHistory) - 1
	t.resp = &t.respHistory[t.respHistIdx].res
	t.assertResults = t.respHistory[t.respHistIdx].asserts

	if r.Err != "" {
		// a transport failure has no body: keep the error text the view shows
		t.jsonRoot = nil
		t.rebuildJSONRows()
		t.respLines = []string{r.Err}
		t.respMeta = ""
	} else {
		if len(r.Body) <= maxTreeBytes {
			t.jsonRoot = parseJSONTree(r.Body)
		} else {
			t.jsonRoot = nil
		}
		t.rebuildJSONRows()
		t.respLines = cappedLines(r.Body, maxTextLines)
	}
	t.assertResults = runAssertions(t.assertions, m.activeEnvs(), &r)
}

func (m *model) toOutgoing(s savedRequest, follow bool, envs []kv) *outgoing {
	auth := m.requestAuth(s.Auth, s.Group) // its own auth, or the folder's
	headers := authHeaders(auth, envs)     // the auth panel's headers, before the user's own
	headers = append(headers, append([]kv(nil), s.Headers...)...)
	bodyType, body := s.BodyType, s.Body
	if bodyType == "graphql" {
		// the wire sees the composed JSON, exactly like the editor's send
		bodyType, body = "json", composeGraphQL(s.GqlQuery, s.GqlVars)
	}
	return &outgoing{
		Method:          s.Method,
		URL:             s.URL,
		Params:          append([]kv(nil), s.Params...),
		Headers:         headers,
		BodyType:        bodyType,
		Body:            body,
		FormFields:      append([]formField(nil), s.FormFields...),
		Envs:            append([]kv(nil), envs...),
		FollowRedirects: follow,
		TimeoutSec:      m.timeoutSec,
		Jar:             m.jar,
		TLSSkipVerify:   m.tlsSkipVerify,
		TLSCACert:       m.tlsCACert,
		ProxyMode:       m.proxyMode,
		ProxyURL:        m.proxyURL,
		OAuth:           oauthSettingsOf(auth, envs),
	}
}
