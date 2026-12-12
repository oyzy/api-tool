package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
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
