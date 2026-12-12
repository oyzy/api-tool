package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAddEnvVarShowsRow(t *testing.T) {
	m := newModel()
	// Start from one empty set: earlier tests may have persisted variables.
	m.envSets = []envSet{{Name: "默认"}}
	m.activeEnvName = "默认"
	driver := open(t, m)

	click(t, driver, "环境")
	click(t, driver, "添加变量")
	waitFor(t, driver, func() bool { return len(m.activeEnvs()) == 1 })
	if !onScreen(t, driver, "名称") || !onScreen(t, driver, "值") {
		t.Fatal("the added env var row is not visible")
	}
}

func TestEnvRename(t *testing.T) {
	m := newModel()
	m.envSets = []envSet{
		{Name: "默认"},
		{Name: "开发", Vars: []kv{{Key: "host", Value: "dev.example.com"}}},
	}
	m.activeEnvName = "开发"

	m.openEnvDialog("开发")
	m.envName = "测试"
	m.confirmEnvDialog()
	if m.envSets[1].Name != "测试" || m.activeEnvName != "测试" {
		t.Fatalf("after rename: sets = %+v active = %q", m.envSets, m.activeEnvName)
	}
	if len(m.envSets[1].Vars) != 1 {
		t.Fatalf("vars = %v, want them kept with the set", m.envSets[1].Vars)
	}
	// the new name reached the store
	data := loadStore()
	var found bool
	for _, e := range data.EnvSets {
		if e.Name == "测试" {
			found = true
		}
	}
	if !found {
		t.Fatalf("store env sets = %+v, want 测试 persisted", data.EnvSets)
	}

	// a duplicate name is rejected, the dialog stays open
	m.openEnvDialog("测试")
	m.envName = "默认"
	m.confirmEnvDialog()
	if m.envSets[1].Name != "测试" {
		t.Fatalf("duplicate rename applied: sets = %+v", m.envSets)
	}
	if !m.envOpen {
		t.Fatal("a rejected rename should keep the dialog open")
	}
	m.envOpen = false

	// an empty name is rejected too
	m.openEnvDialog("测试")
	m.envName = "   "
	m.confirmEnvDialog()
	if m.envSets[1].Name != "测试" || !m.envOpen {
		t.Fatalf("empty rename applied: sets = %+v open = %v", m.envSets, m.envOpen)
	}
}

func TestHistoryGroups(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	yest := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	m := newModel()
	m.history = []savedRequest{
		{Name: "newest", Time: today + " 10:00:00"},
		{Name: "second", Time: today + " 09:00:00"},
		{Name: "old", Time: yest + " 08:00:00"},
		{Name: "ancient", Time: "2020-01-01 07:00:00"},
		{Name: "legacy", Time: "07:30:00"},
	}
	m.rebuildHistRows()
	// 今天, second, newest — wait: newest first. 今天, newest, second, 昨天, old, 2020-01-01, ancient, 更早, legacy
	if len(m.histRows) != 9 {
		t.Fatalf("rows = %+v, want 9", m.histRows)
	}
	if !m.histRows[0].header || m.histRows[0].label != "今天" {
		t.Fatalf("row 0 = %+v, want the 今天 heading", m.histRows[0])
	}
	if m.histRows[1].idx != 0 || m.histRows[2].idx != 1 {
		t.Fatalf("today rows = %+v", m.histRows[1:3])
	}
	if !m.histRows[3].header || m.histRows[3].label != "昨天" || m.histRows[4].idx != 2 {
		t.Fatalf("yesterday = %+v", m.histRows[3:5])
	}
	if !m.histRows[5].header || m.histRows[5].label != "2020-01-01" || m.histRows[6].idx != 3 {
		t.Fatalf("dated = %+v", m.histRows[5:7])
	}
	if !m.histRows[7].header || m.histRows[7].label != "更早" || m.histRows[8].idx != 4 {
		t.Fatalf("legacy = %+v", m.histRows[7:9])
	}
}

func TestHistoryDeleteAndClear(t *testing.T) {
	m := newModel()
	m.history = []savedRequest{{Name: "one"}, {Name: "two"}}
	m.rebuildHistRows()

	m.deleteHistoryEntry(0)
	if len(m.history) != 1 || m.history[0].Name != "two" {
		t.Fatalf("after delete: history = %+v", m.history)
	}
	// the remaining entry keeps its 更早 heading above it
	if len(m.histRows) != 2 || !m.histRows[0].header || m.histRows[1].idx != 0 {
		t.Fatalf("rows = %+v, want the 更早 heading over the entry", m.histRows)
	}

	m.clearHistory()
	if len(m.history) != 0 || len(m.histRows) != 0 {
		t.Fatalf("after clear: history = %+v rows = %+v, want empty", m.history, m.histRows)
	}
}

// TestVarNameFor: a leaf becomes the variable's name; an array index joins
// its parent with an underscore.
func TestVarNameFor(t *testing.T) {
	if got := varNameFor("data.token", "token"); got != "token" {
		t.Fatalf("name = %q, want token", got)
	}
	if got := varNameFor("tags[1]", "1"); got != "tags_1" {
		t.Fatalf("name = %q, want tags_1", got)
	}
	if got := varNameFor("data.0.id", "id"); got != "id" {
		t.Fatalf("name = %q, want id", got)
	}
	if got := varNameFor("data", ""); got != "data" {
		t.Fatalf("name = %q, want data", got)
	}
}

// TestSaveEnvVar: writing an unknown name appends, a known name updates in
// place, and an empty name is rejected.
func TestSaveEnvVar(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	m := newModel()
	m.envSets = []envSet{{Name: "测试", Vars: []kv{{Key: "old", Value: "1"}}}}
	m.activeEnvName = "测试"

	m.saveEnvVar("token", "abc")
	m.saveEnvVar("token", "def") // update in place
	m.saveEnvVar("host", "example.com")
	if m.envSets[0].Vars[0].Key != "old" || m.envSets[0].Vars[0].Value != "1" {
		t.Fatalf("vars[0] = %+v, want old=1 untouched", m.envSets[0].Vars[0])
	}
	if len(m.envSets[0].Vars) != 3 {
		t.Fatalf("vars = %+v, want old + token + host", m.envSets[0].Vars)
	}
	if v := m.envSets[0].Vars[1]; v.Key != "token" || v.Value != "def" {
		t.Fatalf("token var = %+v, want updated to def", v)
	}
	m.saveEnvVar("  ", "x")
	if len(m.envSets[0].Vars) != 3 {
		t.Fatalf("an empty name must be rejected")
	}
	// persisted
	m2 := newModel()
	if len(m2.envSets[0].Vars) != 3 || m2.envSets[0].Vars[1].Value != "def" {
		t.Fatalf("vars after restart = %+v", m2.envSets[0].Vars)
	}
}

// TestHistorySearch: rebuildHistRows honours the query, keeping entries whose
// URL, name or method matches, with the day headings following the survivors.
func TestHistorySearch(t *testing.T) {
	m := newModel()
	m.history = []savedRequest{
		{Name: "GET http://a.example/first", Method: "GET", URL: "http://a.example/first", Time: time.Now().Format("2006-01-02 15:04:05")},
		{Name: "POST http://b.example/second", Method: "POST", URL: "http://b.example/second", Time: time.Now().Format("2006-01-02 15:04:06")},
	}
	m.rebuildHistRows()
	if len(m.histRows) != 3 {
		t.Fatalf("rows = %d, want header + 2 entries", len(m.histRows))
	}

	m.histQuery = "second"
	m.rebuildHistRows()
	if len(m.histRows) != 2 {
		t.Fatalf("filtered rows = %d, want header + 1 entry", len(m.histRows))
	}
	if m.histRows[1].idx != 1 {
		t.Fatalf("kept idx = %d, want the second entry", m.histRows[1].idx)
	}

	m.histQuery = "get http"
	m.rebuildHistRows() // case-insensitive, matches the method too
	if len(m.histRows) != 2 || m.histRows[1].idx != 0 {
		t.Fatalf("method search: rows = %+v", m.histRows)
	}

	m.histQuery = "nomatch"
	m.rebuildHistRows()
	if len(m.histRows) != 0 {
		t.Fatalf("no-match rows = %d, want 0", len(m.histRows))
	}
}

// TestHistoryStatus: a send creates a history entry with an id; the landing
// response writes its status into that entry, surviving newer sends and
// deletions of unrelated entries.
func TestHistoryStatus(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer srv.Close()

	m := newModel()
	freshTabs(m)
	m.t().url = srv.URL
	m.send()
	if m.t().histID == 0 || m.history[0].ID != m.t().histID {
		t.Fatalf("histID = %d, entry ID = %d", m.t().histID, m.history[0].ID)
	}
	firstID := m.history[0].ID

	// the response lands: the entry carries the status
	m.applyResult(0, httpResult{Status: 418}, nil)
	if m.history[0].Status != 418 {
		t.Fatalf("history status = %d, want 418", m.history[0].Status)
	}

	// a second send from the same tab gets its own entry
	m.send()
	if m.history[0].ID == firstID {
		t.Fatal("the second send must create a new entry")
	}
	m.applyResult(0, httpResult{Status: 418}, nil)
	if m.history[0].Status != 418 || m.history[1].Status != 418 {
		t.Fatalf("statuses = %d/%d, want both 418", m.history[0].Status, m.history[1].Status)
	}

	// deleting the newest entry keeps the older one's id lookup honest
	m.deleteHistoryEntry(0)
	if m.history[0].ID != firstID || m.history[0].Status != 418 {
		t.Fatalf("older entry disturbed: %+v", m.history[0])
	}
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
}

func TestMultipleEnvs(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak") // a fresh store: earlier tests may have persisted sets
	m := newModel()
	if len(m.envSets) != 1 {
		t.Fatalf("expected 1 default env set, got %d", len(m.envSets))
	}
	m.envSets = append(m.envSets, envSet{
		Name: "开发",
		Vars: []kv{{Key: "host", Value: "dev.example.com"}},
	})
	m.activeEnvName = "开发"

	envs := m.activeEnvs()
	if len(envs) != 1 || envs[0].Key != "host" || envs[0].Value != "dev.example.com" {
		t.Fatalf("activeEnvs = %v, want [host=dev.example.com]", envs)
	}

	m.activeEnvName = "默认"
	if got := m.activeEnvs(); len(got) != 0 {
		t.Fatalf("default envs = %v, want empty", got)
	}

	m.deleteEnvSet(1)
	if len(m.envSets) != 1 {
		t.Fatalf("after delete: envSets = %d, want 1", len(m.envSets))
	}
	if m.activeEnvName != "默认" {
		t.Fatalf("activeEnvName = %q, want 默认", m.activeEnvName)
	}
}

// TestHistoryKeepsResponseSnapshot: a finished send stores the response with
// its history entry and persists it, so reopening the entry can show it.
func TestHistoryKeepsResponseSnapshot(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	defer func() {
		_ = os.Remove(dataPath)
		_ = os.Remove(dataPath + ".bak")
	}()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Trace", "abc123")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	m := newModel()
	freshTabs(m)
	driver := open(t, m)
	m.t().url = srv.URL + "/users?page=2"
	m.t().method = "POST"
	click(t, driver, "发送")
	waitFor(t, driver, func() bool { return m.t().resp != nil && !m.t().sending })

	h := m.history[0]
	if h.Status != http.StatusCreated || h.RespBody != `{"ok":true}` || h.RespErr != "" {
		t.Fatalf("snapshot = status %d body %q err %q", h.Status, h.RespBody, h.RespErr)
	}
	if h.RespSize != len(`{"ok":true}`) || h.RespTruncated {
		t.Fatalf("size = %d truncated = %v", h.RespSize, h.RespTruncated)
	}
	if !strings.Contains(h.RespStatus, "201") {
		t.Fatalf("status text = %q, want 201", h.RespStatus)
	}
	found := false
	for _, row := range h.RespHeaders {
		if strings.EqualFold(row.Key, "X-Trace") && row.Value == "abc123" {
			found = true
		}
	}
	if !found {
		t.Fatalf("headers = %+v, want X-Trace", h.RespHeaders)
	}

	// the snapshot is part of the workspace file: a restart gets it back
	data := loadStore()
	if len(data.History) == 0 || data.History[0].RespBody != `{"ok":true}` {
		t.Fatalf("stored history = %+v, want the response body", data.History)
	}
}

// TestLoadHistoryRestoresResponse: opening a history entry shows the request
// and the response kept with it, painted in the response area.
func TestLoadHistoryRestoresResponse(t *testing.T) {
	m := newModel()
	freshTabs(m)
	driver := open(t, m)
	body := `{"error":"not found"}`
	m.history = []savedRequest{{
		ID:          7,
		Name:        "GET https://api.example.com/users",
		Method:      "GET",
		URL:         "https://api.example.com/users",
		Time:        "2026-01-02 03:04:05",
		Status:      http.StatusNotFound,
		Ms:          42,
		RespStatus:  "404 Not Found",
		RespHeaders: []kv{{Key: "Content-Type", Value: "application/json"}},
		RespBody:    body,
		RespSize:    len(body),
	}}
	m.rebuildHistRows()
	m.loadHistory(0)
	m.invalidate()

	tab := m.t()
	if tab.method != "GET" || tab.url != "https://api.example.com/users" {
		t.Fatalf("editor = %s %q", tab.method, tab.url)
	}
	if tab.resp == nil || tab.resp.Status != http.StatusNotFound {
		t.Fatalf("resp = %+v, want the stored 404", tab.resp)
	}
	if tab.resp.Body != body || len(tab.resp.Headers) != 1 || tab.resp.StatusText != "404 Not Found" {
		t.Fatalf("resp = body %q headers %+v status text %q", tab.resp.Body, tab.resp.Headers, tab.resp.StatusText)
	}
	if !strings.Contains(tab.respMeta, "42 ms") {
		t.Fatalf("respMeta = %q, want the stored timing", tab.respMeta)
	}
	waitFor(t, driver, func() bool { return shows(driver, "not found") })

	// an entry from before snapshots existed opens with an empty response
	m.history = append([]savedRequest{{
		ID: 8, Method: "GET", URL: "https://api.example.com/old", Time: "2020-01-01 00:00:00",
	}}, m.history...)
	m.rebuildHistRows()
	m.loadHistory(0)
	m.invalidate()
	if m.t().resp != nil {
		t.Fatalf("legacy entry resp = %+v, want nil", m.t().resp)
	}
	waitFor(t, driver, func() bool { return shows(driver, "没有保存响应快照") })
}

func TestCapHistoryBody(t *testing.T) {
	if got, cut := capHistoryBody("hello"); got != "hello" || cut {
		t.Fatalf("small = %q cut = %v", got, cut)
	}

	exact := strings.Repeat("a", maxHistoryBody)
	if got, cut := capHistoryBody(exact); got != exact || cut {
		t.Fatalf("exact body changed: len = %d cut = %v", len(got), cut)
	}

	big := strings.Repeat("a", maxHistoryBody) + "tail"
	got, cut := capHistoryBody(big)
	if !cut || !strings.HasPrefix(got, strings.Repeat("a", 1024)) || !strings.Contains(got, "历史仅保留") {
		t.Fatalf("big: len = %d cut = %v", len(got), cut)
	}

	// a cut in the middle of a rune steps back: the stored text stays valid
	body := strings.Repeat("a", maxHistoryBody-1) + "中" + "tail"
	got, cut = capHistoryBody(body)
	if !cut || !utf8.ValidString(got) || !strings.HasPrefix(got, strings.Repeat("a", maxHistoryBody-1)) || strings.Contains(got, "中") {
		t.Fatalf("rune cut: len = %d cut = %v valid = %v", len(got), cut, utf8.ValidString(got))
	}
}

func TestTrimHistoryResponses(t *testing.T) {
	m := newModel()
	m.history = make([]savedRequest, maxHistoryResponses+3)
	for i := range m.history {
		m.history[i].RespStatus = "200 OK"
		m.history[i].RespBody = "body"
		m.history[i].RespHeaders = []kv{{Key: "X-Test", Value: "1"}}
		m.history[i].RespSize = 4
		m.history[i].RespErr = "err"
		m.history[i].RespTruncated = true
	}
	m.trimHistoryResponses()
	for i, h := range m.history {
		if i < maxHistoryResponses {
			if h.RespStatus != "200 OK" || h.RespBody != "body" || len(h.RespHeaders) != 1 || h.RespSize != 4 || h.RespErr != "err" || !h.RespTruncated {
				t.Fatalf("entry %d lost its snapshot: %+v", i, h)
			}
			continue
		}
		if h.RespStatus != "" || h.RespBody != "" || h.RespHeaders != nil || h.RespSize != 0 || h.RespErr != "" || h.RespTruncated {
			t.Fatalf("entry %d kept its snapshot past the cap: %+v", i, h)
		}
	}
}
