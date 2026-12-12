package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/vivaui/viva/ui"
)

func TestDragReorder(t *testing.T) {
	m := newModel()
	m.groups = []string{"G1", "G2"}
	m.collections = []savedRequest{
		{Name: "a", Group: "G1"},
		{Name: "b", Group: "G1"},
		{Name: "c", Group: "G2"},
	}
	m.rebuildCollRows()
	// rows: G1, a, b, G2, c
	if len(m.collRows) != 5 {
		t.Fatalf("rows = %+v, want 5", m.collRows)
	}

	// drag b before a: same folder, order changes, nothing moves folders
	m.dropCollRow(ui.TreeMove{From: 2, To: 1, Where: ui.TreeDropBefore})
	if m.collections[0].Name != "b" || m.collections[1].Name != "a" {
		t.Fatalf("collections = %+v, want b before a", m.collections)
	}

	// drag c after b across folders: it joins G1 right after b
	// rows are now G1, b, a, G2, c
	m.dropCollRow(ui.TreeMove{From: 4, To: 1, Where: ui.TreeDropAfter})
	if m.collections[1].Name != "c" || m.collections[1].Group != "G1" {
		t.Fatalf("collections = %+v, want c after b in G1", m.collections)
	}

	// drag the G2 folder before G1: the folders swap
	// rows are now G1, b, c, a, G2
	m.dropCollRow(ui.TreeMove{From: 4, To: 0, Where: ui.TreeDropBefore})
	if len(m.groups) != 2 || m.groups[0] != "G2" {
		t.Fatalf("groups = %v, want G2 first", m.groups)
	}

	// the editor's entry index follows the entry it edits
	m.collections = []savedRequest{{Name: "x"}, {Name: "y"}, {Name: "z"}}
	m.t().editing = 2 // z
	m.reorderCollTo(0, 2, true)
	if m.collections[1].Name != "x" {
		t.Fatalf("collections = %+v, want x before z", m.collections)
	}
	if m.t().editing != 2 {
		t.Fatalf("editing = %d, want 2 (z still)", m.t().editing)
	}
}

// freshTabs drops any tabs a previous test persisted: tabs now survive
// restarts through the store, so a test that counts or indexes them starts
// from one blank tab.
func freshTabs(m *model) {
	m.tabs = nil
	m.tabSeq = 0
	m.newTab()
	m.tabIdx = 0
}

func TestNewRequest(t *testing.T) {
	m := newModel()
	freshTabs(m)
	driver := open(t, m)
	m.t().method = "POST"
	m.t().url = "https://example.com"
	m.t().params = []kv{{Key: "a", Value: "1"}}
	m.t().bodyType = "json"
	m.t().body = `{"x":1}`
	m.invalidate()

	click(t, driver, "新建")
	waitFor(t, driver, func() bool { return m.t().method == "GET" && m.t().url == "" })
	if len(m.t().params) != 0 || m.t().body != "" || m.t().bodyType != "none" {
		t.Fatalf("new request did not clear: method=%s url=%q params=%d bodyType=%s body=%q",
			m.t().method, m.t().url, len(m.t().params), m.t().bodyType, m.t().body)
	}
	// 新建 now opens a second tab; the first keeps what it held
	if len(m.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2 after 新建", len(m.tabs))
	}
	first := m.tabs[0]
	if first.method != "POST" || first.url != "https://example.com" || len(first.params) != 1 || first.body != `{"x":1}` {
		t.Fatalf("the first tab lost its request: %s %q", first.method, first.url)
	}
}

// TestRequestTabs drives the tab strip: a request per tab, switching by click,
// closing by ×, and a collection entry focused in its own tab instead of
// opened twice.
func TestRequestTabs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tab":true}`)
	}))
	defer srv.Close()

	m := newModel()
	freshTabs(m)
	driver := open(t, m)

	// tab 0 sends and holds a response
	m.t().url = srv.URL
	m.invalidate()
	click(t, driver, "发送")
	waitFor(t, driver, func() bool { return m.t().resp != nil && !m.t().sending })

	// a new tab is blank; tab 0 keeps its response behind it
	click(t, driver, "新建标签")
	waitFor(t, driver, func() bool { return len(m.tabs) == 2 && m.tabIdx == 1 && m.t().url == "" })
	if m.tabs[0].resp == nil {
		t.Fatal("the first tab lost its response")
	}

	// the two tabs hold different requests at the same time
	m.t().url = srv.URL + "/second"
	m.invalidate()
	click(t, driver, "发送")
	waitFor(t, driver, func() bool { return m.t().resp != nil && !m.t().sending })
	if m.tabs[0].url == m.tabs[1].url {
		t.Fatal("both tabs hold the same URL")
	}

	// clicking the first chip switches back: the response is still there
	clickN(t, driver, "GET 127.0.0.1", 0)
	waitFor(t, driver, func() bool { return m.tabIdx == 0 && m.t().url == srv.URL })
	if m.t().resp == nil {
		t.Fatal("the first tab lost its response while in the background")
	}

	// closing the second tab from its × asks first (it has unsaved changes)
	clickN(t, driver, "关闭标签", 1)
	waitFor(t, driver, func() bool { return shows(driver, "有未保存的修改") })
	click(t, driver, "直接关闭")
	waitFor(t, driver, func() bool { return len(m.tabs) == 1 && m.tabIdx == 0 })

	// the last tab closes into a fresh blank one, never nothing (it is dirty
	// too: the request it sent was never saved)
	click(t, driver, "关闭标签")
	waitFor(t, driver, func() bool { return shows(driver, "有未保存的修改") })
	click(t, driver, "直接关闭")
	waitFor(t, driver, func() bool { return len(m.tabs) == 1 && m.t().url == "" && m.t().resp == nil })

	// a collection entry opens in a new tab, then focuses when clicked again
	idx := len(m.collections) // the store may already carry entries from earlier tests
	m.collections = append(m.collections, savedRequest{Name: "用户接口", Method: "GET", URL: srv.URL + "/users"})
	m.rebuildCollRows()
	m.loadCollection(idx)
	waitFor(t, driver, func() bool { return len(m.tabs) == 2 && m.t().url == srv.URL+"/users" })
	m.loadCollection(idx)
	waitFor(t, driver, func() bool { return len(m.tabs) == 2 && m.tabIdx == 1 }) // focused, not duplicated
}

// TestTabDirtyAndDuplicate drives the chip's orange dot and the 复制接口
// action: a blank tab is clean, typing dirties it, saving cleans it, and a
// duplicate inserts a copy after the original while later tabs' entries follow
// the shift.
func TestTabDirtyAndDuplicate(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.collections = nil // earlier tests persist entries; this one counts them
	if m.tabDirty(m.t()) {
		t.Fatal("a fresh blank tab must be clean")
	}
	m.t().url = "https://api.example.com"
	if !m.tabDirty(m.t()) {
		t.Fatal("a tab with a URL and no entry must be dirty")
	}

	// saving attaches the tab to a collection entry: clean again
	s := m.t().toSaved("接口")
	m.collections = append(m.collections, s)
	m.t().editing = len(m.collections) - 1
	if m.tabDirty(m.t()) {
		t.Fatal("a tab matching its entry must be clean")
	}
	m.t().body = `{"a":1}`
	if !m.tabDirty(m.t()) {
		t.Fatal("an edited tab must be dirty")
	}
	m.t().body = ""

	// a tab editing a LATER entry follows the insert
	m.collections = append(m.collections, savedRequest{Name: "稍后"})
	m.rebuildCollRows()
	m.openTab()
	m.tabs[1].editing = 1

	m.duplicateCollection(0)
	if len(m.collections) != 3 {
		t.Fatalf("collections = %d, want 3 after duplicate", len(m.collections))
	}
	if m.collections[1].Name != "接口 副本" {
		t.Fatalf("copy name = %q, want 接口 副本", m.collections[1].Name)
	}
	if m.collections[1].URL != "https://api.example.com" {
		t.Fatalf("copy URL = %q, want the original's", m.collections[1].URL)
	}
	if m.collections[2].Name != "稍后" {
		t.Fatalf("collections[2] = %q, want 稍后 pushed back", m.collections[2].Name)
	}
	if m.tabs[0].editing != 0 {
		t.Fatalf("tabs[0].editing = %d, want 0 (still the original)", m.tabs[0].editing)
	}
	if m.tabs[1].editing != 2 {
		t.Fatalf("tabs[1].editing = %d, want 2 (稍后 moved 1→2)", m.tabs[1].editing)
	}
	if m.tabDirty(m.tabs[0]) {
		t.Fatal("the original tab must still be clean")
	}
}

// TestTabsPersistAcrossRestart: persist() writes the open tabs, a new model
// reads them back — requests, sub-tabs, the entry each edits, which tab was
// active, and baselines that keep the URL from rewriting itself on the first
// paint.
func TestTabsPersistAcrossRestart(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak") // a fresh store: earlier tests may have persisted tabs
	m := newModel()
	m.collections = nil

	// tab 0: a request that edits a collection entry
	m.t().method = "POST"
	m.t().url = "https://api.example.com/a?x=1"
	m.t().params = []kv{{Key: "x", Value: "1"}}
	m.t().headers = []kv{{Key: "Authorization", Value: "hand"}}
	m.t().bodyType = "json"
	m.t().body = `{"n":1}`
	m.t().auth = authConfig{Type: "bearer", Token: "tok"}
	m.t().reqTab = "请求体"
	s := m.t().toSaved("接口A")
	m.collections = append(m.collections, s)
	m.t().editing = 0
	if m.tabDirty(m.t()) {
		t.Fatal("tab 0 must be clean before the restart")
	}

	// tab 1: a separate request, on screen when the window closes
	m.openTab()
	m.tabs[1].method = "GET"
	m.tabs[1].url = "https://b.example/list"
	m.tabIdx = 1
	m.persist()

	m2 := newModel() // the restart
	if len(m2.tabs) != 2 {
		t.Fatalf("tabs after restart = %d, want 2", len(m2.tabs))
	}
	if m2.tabIdx != 1 {
		t.Fatalf("active tab = %d, want 1", m2.tabIdx)
	}
	a := m2.tabs[0]
	if a.method != "POST" || a.url != "https://api.example.com/a?x=1" ||
		len(a.params) != 1 || len(a.headers) != 1 || a.bodyType != "json" ||
		a.body != `{"n":1}` || a.auth.Token != "tok" || a.reqTab != "请求体" {
		t.Fatalf("tab 0 restored as %s %q %v %v %s %q %+v %s", a.method, a.url, a.params, a.headers, a.bodyType, a.body, a.auth, a.reqTab)
	}
	if a.editing != 0 {
		t.Fatalf("tab 0 editing = %d, want 0", a.editing)
	}
	if a.urlSeen != a.url {
		t.Fatalf("tab 0 urlSeen = %q, want the restored URL (no rewrite on first paint)", a.urlSeen)
	}
	if a.bodyCheck.msg != "" {
		t.Fatalf("tab 0 bodyCheck = %+v, want valid", a.bodyCheck)
	}
	if m2.tabs[1].url != "https://b.example/list" || m2.tabs[1].method != "GET" {
		t.Fatalf("tab 1 restored as %s %q", m2.tabs[1].method, m2.tabs[1].url)
	}
	if m2.tabDirty(m2.tabs[0]) {
		t.Fatal("tab 0 must still be clean after the restart")
	}

	// an entry deleted while away leaves the tab editing nothing
	m2.collections = nil
	m2.persist()
	m3 := newModel()
	if m3.tabs[0].editing != -1 {
		t.Fatalf("editing after the entry vanished = %d, want -1", m3.tabs[0].editing)
	}
}

// TestCloseTabGuard: a dirty tab opens the confirmation and stays until
// 直接关闭 or 保存并关闭; a clean tab closes at once.
func TestCloseTabGuard(t *testing.T) {
	m := newModel()
	m.collections = nil
	freshTabs(m)

	// a clean fresh tab closes without asking — and as the last tab, it is
	// replaced by another fresh one rather than leaving nothing
	m.requestCloseTab(0)
	if len(m.tabs) != 1 || m.t().url != "" {
		t.Fatalf("a clean tab must close into a fresh blank one")
	}
	m.newTab()

	// a tab editing an entry with local edits: the guard holds it
	m.collections = append(m.collections, savedRequest{Name: "接口", Method: "GET", URL: "https://a.example"})
	m.rebuildCollRows()
	m.tabs[0].editing = 0
	m.tabs[0].applySaved(m.collections[0])
	m.tabs[0].url = "https://edited.example" // dirty now
	m.requestCloseTab(0)
	if !m.closeTabOpen || len(m.tabs) != 2 {
		t.Fatalf("dirty tab: closeTabOpen = %v tabs = %d, want the dialog and both tabs kept", m.closeTabOpen, len(m.tabs))
	}

	// 保存并关闭 writes the tab into the entry, then closes it
	id := m.pendingClose
	m.saveAndCloseTab(id)
	if len(m.tabs) != 1 {
		t.Fatalf("save-and-close left both tabs open")
	}
	if m.collections[0].URL != "https://edited.example" {
		t.Fatalf("entry after save = %q, want the tab's URL", m.collections[0].URL)
	}
	if m.closeTabOpen {
		t.Fatal("the dialog must be closed after saving")
	}

	// 直接关闭 keeps the entry untouched: the tab dies with its local edits,
	// and as the last tab it is replaced by a fresh blank one
	m.tabs[0].body = "local edits"
	m.requestCloseTab(0)
	if !m.closeTabOpen {
		t.Fatal("the dirty tab must open the confirmation")
	}
	m.closeTabByID(m.pendingClose)
	if len(m.tabs) != 1 || m.tabs[0].url != "" {
		t.Fatalf("tabs after 直接关闭 = %d, want one fresh blank", len(m.tabs))
	}
	if m.collections[0].URL != "https://edited.example" {
		t.Fatalf("entry after 直接关闭 = %q, want untouched", m.collections[0].URL)
	}
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
}
