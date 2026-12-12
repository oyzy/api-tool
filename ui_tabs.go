package main

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// tabState is one open request tab: the editor's fields, the two-way sync's
// baselines, the response — everything a request owns. The model holds a slice
// of them and the page reads the active one through m.t(); switching tabs is
// switching which slice element the page declares.
type tabState struct {
	id int // stable identity for the strip's rows

	// the editor
	method          string
	url             string
	reqTab          string // "参数" | "认证" | "请求头" | "请求体"
	params          []kv
	headers         []kv
	bodyType        string
	body            string
	gqlQuery        string // the GraphQL editor's query (bodyType graphql)
	gqlVars         string // the GraphQL editor's variables, as JSON text
	formFields      []formField
	followRedirects bool
	auth            authConfig  // the auth panel; its headers are synthesized at send time
	assertions      []assertion // declarative checks, evaluated against the response
	assertList      ui.ListState
	assertResults   []assertResult

	paramList  ui.ListState
	headerList ui.ListState
	formList   ui.ListState

	// the two-way sync's baselines and the body's live JSON check
	urlSeen    string
	paramsSeen string
	bodySeen   string
	bodyCheck  bodyCheck

	// the response tree's search, and the kv table in bulk-edit mode
	jsonSearch     string
	jsonSearchSeen string
	bulkEdit       string // which kv table (参数/请求头) is text-edited, "" = none
	bulkText       string

	// editing is the index of the collection entry this tab holds, -1 when it
	// is a fresh request (a save then appends)
	editing int
	histID  int64 // the history entry this tab's send created (0 = none)
	// fromHistory marks a tab opened from a history entry; entries saved
	// before response snapshots existed have no response to show.
	fromHistory bool

	// the response
	resp      *httpResult
	respTab   string // "响应体" | "响应头"
	respLines []string
	respMeta  string
	sending   bool
	sendKey   *outgoing
	eff       *ui.EffectState[httpResult, *outgoing] // this tab's own send, so tabs send concurrently

	// the response body as a JSON tree, alongside the plain-text lines
	jsonRoot *jsonNode
	jsonRows []*jsonNode
	jsonTree ui.TreeState
	respView string // "树" | "文本" | "对比"
	textWrap bool   // the 文本 view folds long lines instead of scrolling sideways

	// the 对比 view's cached alignment of this response against the chosen one
	diffBase    int        // the response it compares against
	diffBaseSel string     // the Choice's bound option text
	diffOpts    []string   // "响应 1"…"响应 M", rebuilt when the history grows
	diffLines   []diffLine // the cached alignment, keyed by the two indices below
	diffKeyA    int
	diffKeyB    int

	// the last few responses of this tab, for comparing runs — each entry
	// carries the assertion results computed against IT
	respHistory []respRun
	respHistIdx int // which one is on screen (len-1 = newest)

	codeOpen bool
}

// t is the tab on screen. The page and the editor's helpers read the request
// through it; a click that switches tabs makes the next paint read another.
func (m *model) t() *tabState {
	return m.tabs[m.tabIdx]
}

// newTab appends a fresh request tab and returns it. Its send effect is its
// own: two tabs can be in flight at once, and switching tabs never cancels a
// request — the page declares every tab's effect that has one pending.
func (m *model) newTab() *tabState {
	m.tabSeq++
	// A pointer, not a value in the slice: a tabState carries ui widget states
	// (the JSON tree) whose declare callbacks pin the struct's address — a
	// slice append would copy them and strand the callbacks on the old copy.
	t := &tabState{
		id:              m.tabSeq,
		method:          "GET",
		reqTab:          "参数",
		bodyType:        "none",
		respTab:         "响应体",
		respView:        "树",
		followRedirects: true,
		editing:         -1,
		bodyCheck:       bodyCheck{valid: true}, // an empty body is valid; the zero state would render as an error
	}
	t.eff = ui.NewEffectKeyed[httpResult, *outgoing](doRequest)
	t.jsonTree.Node = m.jsonNodeAt
	m.tabs = append(m.tabs, t)
	return t
}

// openTab appends a fresh tab and makes it the one on screen.
func (m *model) openTab() *tabState {
	t := m.newTab()
	m.tabIdx = len(m.tabs) - 1
	return t
}

// closeTab removes tab i; the last tab is replaced by a fresh one, so the
// window never shows an empty editor area.
func (m *model) closeTab(i int) {
	if i < 0 || i >= len(m.tabs) {
		return
	}
	m.tabs = append(m.tabs[:i], m.tabs[i+1:]...)
	if len(m.tabs) == 0 {
		m.newTab()
		m.tabIdx = 0
		return
	}
	if m.tabIdx >= len(m.tabs) {
		m.tabIdx = len(m.tabs) - 1
	}
}

// reorderTab moves a dragged tab to where it dropped; the strip keeps the
// focused tab focused no matter how the others shift.
func (m *model) reorderTab(from, to int) {
	if from < 0 || to < 0 || from >= len(m.tabs) || to >= len(m.tabs) || from == to {
		return
	}
	active := m.tabs[m.tabIdx].id
	t := m.tabs[from]
	m.tabs = append(m.tabs[:from], m.tabs[from+1:]...)
	if from < to {
		to--
	}
	m.tabs = append(m.tabs[:to], append([]*tabState{t}, m.tabs[to:]...)...)
	for i := range m.tabs {
		if m.tabs[i].id == active {
			m.tabIdx = i
			break
		}
	}
	m.invalidate()
}

// cycleTab moves the focus one tab over, wrapping at both ends.
func (m *model) cycleTab(delta int) {
	n := len(m.tabs)
	if n < 2 {
		return
	}
	m.tabIdx = ((m.tabIdx+delta)%n + n) % n
}

// closeTabByID closes the tab with the given id, whichever index it sits at
// now: the strip's rows are keyed by id, not index.
func (m *model) closeTabByID(id int) {
	for i := range m.tabs {
		if m.tabs[i].id == id {
			m.closeTab(i)
			return
		}
	}
}

// closeTabs closes several tabs at once; when any of them carries unsaved
// changes, one confirmation covers the whole batch (the per-tab dialog would
// be a chain of interruptions).
func (m *model) closeTabs(idxs []int) {
	var ids []int
	dirty := 0
	for _, i := range idxs {
		if i < 0 || i >= len(m.tabs) {
			continue
		}
		ids = append(ids, m.tabs[i].id)
		if m.tabDirty(m.tabs[i]) {
			dirty++
		}
	}
	if len(ids) == 0 {
		return
	}
	if dirty == 0 {
		m.closeTabsByID(ids)
		return
	}
	m.batchCloseIDs = ids
	m.batchCloseText = fmt.Sprintf("将要关闭 %d 个标签，其中 %d 个有未保存的修改，关闭后这些修改不会保留。", len(ids), dirty)
	m.batchCloseOpen = true
}

// closeTabsByID closes the given tabs by id; closing the last one leaves a
// fresh blank, the same rule a single close follows.
func (m *model) closeTabsByID(ids []int) {
	for _, id := range ids {
		m.closeTabByID(id)
	}
}

// batchCloseDialog confirms a multi-tab close whose targets include dirty
// tabs.
func (m *model) batchCloseDialog(c ui.C) {
	ui.Modal(c, &m.batchCloseOpen, "关闭标签", func() {
		ui.Text(c, m.batchCloseText).FontSize(13)
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.batchCloseOpen = false
			}
			if ui.Button(c, "直接关闭").Destructive().Clicked() {
				ids := m.batchCloseIDs
				m.batchCloseOpen = false
				c.After(func() { m.closeTabsByID(ids) })
			}
		})
	})
}

// requestCloseTabByID stands between a close gesture and the actual close: a
// tab with unsaved changes gets a confirmation, a clean one closes at once.
func (m *model) requestCloseTabByID(id int) {
	for i := range m.tabs {
		if m.tabs[i].id == id {
			m.requestCloseTab(i)
			return
		}
	}
}

// requestCloseTab is the index form of requestCloseTabByID.
func (m *model) requestCloseTab(i int) {
	if i < 0 || i >= len(m.tabs) {
		return
	}
	if !m.tabDirty(m.tabs[i]) {
		m.closeTab(i)
		return
	}
	m.pendingClose = m.tabs[i].id
	m.closeTabOpen = true
}

// saveAndCloseTab writes the tab's request into the collection entry it edits
// (a fresh tab has nothing to save) and closes it without further ado.
func (m *model) saveAndCloseTab(id int) {
	for i := range m.tabs {
		if m.tabs[i].id != id {
			continue
		}
		t := m.tabs[i]
		if t.editing >= 0 && t.editing < len(m.collections) {
			s := t.toSaved(m.collections[t.editing].Name)
			s.Group = m.collections[t.editing].Group
			m.collections[t.editing] = s
			m.persist()
		}
		m.closeTabOpen = false // the tab is gone; its confirmation goes with it
		m.closeTab(i)
		return
	}
}

// closeTabDialog stands between the × and a dirty tab's removal.
func (m *model) closeTabDialog(c ui.C) {
	title := "该标签"
	for i := range m.tabs {
		if m.tabs[i].id == m.pendingClose {
			title = m.tabTitle(m.tabs[i])
			break
		}
	}
	ui.Modal(c, &m.closeTabOpen, "关闭标签", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, "「"+title+"」有未保存的修改，关闭后这些修改不会保留。").FontSize(13)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.closeTabOpen = false
			}
			if ui.Button(c, "直接关闭").Destructive().Clicked() {
				id := m.pendingClose
				m.closeTabOpen = false
				c.After(func() { m.closeTabByID(id) })
			}
			t := m.tabByID(m.pendingClose)
			if t != nil && t.editing >= 0 {
				if ui.Button(c, "保存并关闭").Clicked() {
					id := m.pendingClose
					m.closeTabOpen = false
					c.After(func() { m.saveAndCloseTab(id) })
				}
			}
		})
	})
}

// tabByID finds a tab by its id.
func (m *model) tabByID(id int) *tabState {
	for i := range m.tabs {
		if m.tabs[i].id == id {
			return m.tabs[i]
		}
	}
	return nil
}

// focusTabID brings the tab with the given id to the front.
func (m *model) focusTabID(id int) {
	for i := range m.tabs {
		if m.tabs[i].id == id {
			m.tabIdx = i
			return
		}
	}
}

// tabTitle names a tab: the collection entry it edits, else the request's
// host and path, else 未命名. The path stays so two tabs on one host (one at
// /users, one at /orders) are told apart; Ellipsis keeps the chip short.
func (m *model) tabTitle(t *tabState) string {
	if t.editing >= 0 && t.editing < len(m.collections) {
		return m.collections[t.editing].Name
	}
	s := strings.TrimSpace(t.url)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(s, "/")
	if s != "" {
		return s
	}
	return "未命名"
}

// tabDirty says whether the tab's request differs from the collection entry it
// edits — the orange dot on the chip. A tab with no entry is dirty once it
// holds anything worth saving; a fresh blank one is clean.
func (m *model) tabDirty(t *tabState) bool {
	if t.editing < 0 || t.editing >= len(m.collections) {
		return t.url != "" || t.body != "" || t.bodyType != "none" ||
			len(t.formFields) > 0 || kvRowsHaveContent(t.params) || kvRowsHaveContent(t.headers)
	}
	s := m.collections[t.editing]
	return t.method != s.Method || t.url != s.URL || t.bodyType != s.BodyType || t.body != s.Body ||
		!kvRowsEqual(t.params, s.Params) || !kvRowsEqual(t.headers, s.Headers) ||
		!formRowsEqual(t.formFields, s.FormFields) || t.auth != s.Auth
}

func kvRowsHaveContent(rows []kv) bool {
	for _, r := range rows {
		if r.Key != "" || r.Value != "" {
			return true
		}
	}
	return false
}

func kvRowsEqual(a, b []kv) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key || a[i].Value != b[i].Value || a[i].Disabled != b[i].Disabled {
			return false
		}
	}
	return true
}

func formRowsEqual(a, b []formField) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key || a[i].Value != b[i].Value || a[i].FilePath != b[i].FilePath ||
			a[i].IsFile != b[i].IsFile || a[i].Disabled != b[i].Disabled {
			return false
		}
	}
	return true
}

// tabStrip paints the open requests as chips over the editor: one chip per tab
// — its method's dot, its name, a close × — and a + to open another. Rows are
// keyed by the tab's id so a click lands on the tab that drew it, not on
// whichever one sits at that index now.
func (m *model) tabStrip(c ui.C, theme *ui.Theme) {
	// Sideways scroll: past a handful of tabs the chips would clip against the
	// window edge and the ones beyond would be unreachable. The + stays out,
	// pinned at the right.
	ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
		ui.Scroll(c).Sideways().Grow(1).Height(34).Scrollbars().Children(func() {
			ui.Row(c).Gap(4).Items(ui.Center).Children(func() {
				idToTab := map[gfx.ID]int{}
				for i := range m.tabs {
					t := m.tabs[i]
					id, active := t.id, i == m.tabIdx
					base := theme.Muted
					if active {
						base = theme.Card
					}
					title := m.tabTitle(t)
					hitID := ui.ID(c)
					idToTab[hitID] = i // the INDEX: reorderTab splices by index
					dragged := m.tabDrag.Dragging() && m.tabDrag.Source() == hitID
					chip := ui.Row(c.KeyInt(id)).Height(30).MaxWidth(190).PadX(10).Gap(6).Items(ui.Center).
						Background(base).Radius(theme.Metrics.RadiusControl).
						Hit(hitID, t.method+" "+title).Tooltip("切换到此标签（Ctrl+W 关闭）").
						Hover(ui.Look{}.Background(theme.Hover))
					if dragged {
						chip = chip.Opacity(0.4)
					}
					chip = chip.DragSource(&m.tabDrag).DropTarget(&m.tabDrag,
						func(source, target gfx.ID) bool { return source != target },
						func(source, target gfx.ID) {
							// the drop callback is the last paint's closure: its
							// c is stale, so mutate the model directly instead
							// of queuing through c.After
							from, ok1 := idToTab[source]
							to, ok2 := idToTab[target]
							if ok1 && ok2 && from != to {
								m.reorderTab(from, to)
							}
						},
					).Children(func() {
						ui.Icon(c, dotIcon(methodColor(t.method)))
						ui.Text(c, title).FontSize(12).Ellipsis()
						// Postman's orange dot: the request differs from the entry
						// it edits (or has never been saved)
						if m.tabDirty(t) {
							ui.Text(c, "●").FontSize(9).Color(methodColor("POST"))
						}
						if t.sending {
							ui.Spinner(c)
						}
						if ui.Button(c, "关闭标签").XSmall().Ghost().Icon(icoClose).IconOnly().Clicked() {
							c.After(func() { m.requestCloseTabByID(id) })
						}
					})
					if chip.Clicked() {
						c.After(func() { m.focusTabID(id) })
					}
					idx := i
					ui.ContextMenu(c, chip, func(menu *ui.MenuItems) {
						if menu.Item("关闭其他").Clicked() {
							c.After(func() {
								var idxs []int
								for j := range m.tabs {
									if j != idx {
										idxs = append(idxs, j)
									}
								}
								m.closeTabs(idxs)
							})
						}
						if menu.Item("关闭右侧").Disabled(idx >= len(m.tabs)-1).Clicked() {
							c.After(func() {
								var idxs []int
								for j := idx + 1; j < len(m.tabs); j++ {
									idxs = append(idxs, j)
								}
								m.closeTabs(idxs)
							})
						}
						menu.Separator()
						if menu.Item("全部关闭").Clicked() {
							c.After(func() {
								var idxs []int
								for j := range m.tabs {
									idxs = append(idxs, j)
								}
								m.closeTabs(idxs)
							})
						}
					})
				}
			})
		})
		if ui.Button(c, "新建标签").Small().Ghost().Icon(icoPlus).IconOnly().Tooltip("新建请求标签（Ctrl+T）").Clicked() {
			c.After(func() { m.newRequest() })
		}
	})
}

// newRequest opens a fresh tab; the one behind keeps what it held, so an
// in-progress request is never lost by Ctrl+N or the 新建 button.
func (m *model) newRequest() {
	m.openTab()
}
