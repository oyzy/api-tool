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
	headers := authHeaders(m.t().auth, envs) // the auth panel's headers, before the user's own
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
	entry.ID = m.historySeq
	entry.Time = time.Now().Format("2006-01-02 15:04:05")
	m.history = append([]savedRequest{entry}, m.history...)
	m.t().histID = entry.ID
	if len(m.history) > 200 {
		m.history = m.history[:200]
	}
	m.trimHistoryResponses()
	m.rebuildHistRows()
	m.persist()
}

// trimHistoryResponses drops the snapshots of entries past the newest
// maxHistoryResponses: rewriting the store after every send stays small, and
// the recent history — the part one actually reopens — keeps its responses.
func (m *model) trimHistoryResponses() {
	for i := maxHistoryResponses; i < len(m.history); i++ {
		h := &m.history[i]
		h.RespStatus = ""
		h.RespHeaders = nil
		h.RespBody = ""
		h.RespSize = 0
		h.RespErr = ""
		h.RespTruncated = false
	}
}

// capHistoryBody bounds the body a history entry keeps. A cut inside a rune is
// pulled back to the rune's start so the stored text stays valid UTF-8.
func capHistoryBody(body string) (string, bool) {
	if len(body) <= maxHistoryBody {
		return body, false
	}
	cut := maxHistoryBody
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	return body[:cut] + "\n…（历史仅保留响应前 128 KiB，完整响应请重新发送）", true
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
				body, truncated := capHistoryBody(r.Body)
				h := &m.history[hi]
				h.Status = r.Status
				h.Ms = r.Elapsed.Milliseconds()
				h.RespStatus = r.StatusText
				h.RespHeaders = append([]kv(nil), r.Headers...)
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
	headers := authHeaders(s.Auth, envs) // the auth panel's headers, before the user's own
	headers = append(headers, append([]kv(nil), s.Headers...)...)
	return &outgoing{
		Method:          s.Method,
		URL:             s.URL,
		Params:          append([]kv(nil), s.Params...),
		Headers:         headers,
		BodyType:        s.BodyType,
		Body:            s.Body,
		FormFields:      append([]formField(nil), s.FormFields...),
		Envs:            append([]kv(nil), envs...),
		FollowRedirects: follow,
		TimeoutSec:      m.timeoutSec,
	}
}
