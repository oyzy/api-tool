package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "embed"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// iconPNG is the application's picture; viva build also embeds it into the
// exe's resources, and the config hands it to the running window's taskbar.
//
//go:embed icon.png
var iconPNG []byte

// model is everything the window shows. The page only reads it; a click handled
// where its control is declared is the only place that changes it.
type model struct {
	// sidebar
	sidebar     string // "收藏" | "历史" | "环境" | "Mock"
	collections []savedRequest
	history     []savedRequest
	histList    ui.ListState
	collQuery   string
	// collQuerySeen is the query the visible rows were built for: a new one
	// rebuilds them before the tree declares.
	collQuerySeen string
	histRows      []histRow // the history list's rows, a heading before each day
	histQuery     string
	histQuerySeen string
	histFailOnly  bool // 只看失败：只显示状态码 4xx/5xx 的条目

	// collection groups: named folders in order, their members reference them
	// by name; collRows is the flattened rows the tree shows
	groups    []string
	collapsed map[string]bool
	collRows  []collRow
	collTree  ui.TreeState

	// request tabs: every open request with its own editor, response and
	// baselines; tabIdx is the one on screen
	tabs   []*tabState
	tabIdx int
	tabSeq int // the id the next tab gets

	// env
	envSets       []envSet
	activeEnvName string
	envList       ui.ListState

	// layout
	splitSide ui.SplitterState
	split     ui.SplitterState

	// chrome
	toaster      ui.Toaster
	theme        ui.Theme
	themeIdx     int  // the entry of themePresets on screen
	followSystem bool // the theme follows the system's light/dark look

	themeMenuOpen bool

	// save dialog
	saveOpen    bool
	saveName    string
	saveOptions []string // 分组 choices while the dialog is open
	saveGroup   string   // the chosen 分组 option

	// group dialog: groupRename is the path a rename starts from (empty when
	// the dialog creates a folder), groupParent the folder the new one nests in
	groupOpen   bool
	groupName   string
	groupRename string
	groupParent string

	// clear-history confirmation
	confirmOpen bool

	// import menu (cURL 命令 / 集合 JSON 文件) and the cURL import dialog
	importMenuOpen bool
	importOpen     bool
	importText     string

	// env dialog: envOld is the environment set being renamed
	envOpen     bool
	envName     string
	envOld      string
	envMenuOpen bool

	// code menu
	// (codeOpen moved into tabState: each tab has its own menu)

	// settings menu and the data-directory dialog
	settingsMenuOpen bool
	dataDirOpen      bool
	dataDirNew       string

	// about dialog and the delete-collection confirmation
	aboutOpen      bool
	deleteCollOpen bool
	deleteCollIdx  int

	// close-tab confirmation for tabs with unsaved changes
	closeTabOpen bool
	pendingClose int // the tab's id awaiting confirmation

	// request settings dialog (the live value lives in the store as TimeoutSec)
	reqSettingsOpen bool
	timeoutText     string
	timeoutSec      int

	// history ids: entries are updated in place (the response's status lands
	// after the entry exists), identified by id so deletions and new sends
	// cannot misplace them
	historySeq int64

	// save-response-value-as-variable dialog
	varOpen  bool
	varName  string
	varValue string
	varEnv   string // the env set the dialog saves into

	// update check
	updateEff   *ui.EffectState[updateInfo, int]
	updateSeq   int
	updateInfo  updateInfo
	updateOpen  bool
	dlEff       *ui.EffectState[dlResult, string]
	dlInfo      updateInfo
	dlKey       string
	updateReady bool // the swap is on disk; only a restart is left
	dlSeq       int

	// collection runner
	runEff     *ui.EffectState[httpResult, *outgoing]
	running    bool
	runQueue   []runStep
	runIndex   int
	runKey     *outgoing
	runResults []runResult
	runFolded  bool // a finished run collapses to its summary line

	// 数据驱动运行: the CSV the user picked, and the confirm dialog's state
	dataRunOpen    bool
	dataRunIndices []int
	dataRunFile    string
	dataRunCols    []string
	dataRunRows    [][]string

	// mock 服务: canned endpoints served on 127.0.0.1 while started. The UI
	// edits mockRules freely; publishMockRules snapshots them for the server
	// goroutine whenever the content changes.
	mockRules       []mockRule
	mockPort        int
	mockPortText    string
	mockSrv         *http.Server
	mockMu          sync.Mutex // guards mockServeRules, mockSrv, mockOn, mockStartErr
	mockServeRules  []mockRule
	mockFingerprint uint64
	mockOn          bool
	mockStartErr    string
	mockList        ui.ListState
	mockOpen        bool
	mockEdit        int
	mockStatusDraft string
	mockDraft       string

	// 连接调试 (WebSocket / SSE): the receive goroutine feeds connEvents, the
	// page drains it each paint, so connLog needs no lock. connWS is the one
	// field both sides touch, guarded by connWSMu.
	connType   string
	connURL    string
	connDraft  string
	connOn     bool
	connLog    []connEvent
	connEvents chan connEvent
	connWS     *wsConn
	connWSMu   sync.Mutex
	connCancel context.CancelFunc

	// 批量关闭标签: one confirmation covers a batch with dirty members
	batchCloseOpen bool
	batchCloseText string
	batchCloseIDs  []int

	// 标签拖拽重排: the chips are the drag's sources and targets
	tabDrag ui.DragState

	// Mock 命中记录: the server goroutine feeds the channel, the page drains it
	mockHits    chan mockHit
	mockHitsLog []mockHit

	// repaint trigger
	inv *app.Invalidator

	// c is the page context of the current paint, for the trees' row-content
	// functions, which ui.Tree calls back without one. It is set at the top of
	// every paint and used only while that paint declares.
	c ui.C // viva:ignore kept-context

	// the trees' callbacks, made once: method values made per paint allocate
	collNodeFn    func(int) ui.TreeNode
	collLabelFn   func(int) string
	collContentFn func(int)
	jsonNodeFn    func(int) ui.TreeNode
	jsonLabelFn   func(int) string
	jsonContentFn func(int)
}

// runResult is one finished request of a collection run.
// runStep is one entry of a run's queue: a collection entry, and the data row
// it runs with (row -1 is a plain run without data).
type runStep struct {
	idx, row int
}

type runResult struct {
	name         string
	row          int // the data row this step ran with, -1 = plain run
	status       int
	elapsed      time.Duration
	ok           bool
	err          string
	assertTotal  int
	assertFailed int
	assertDetail string // the failed assertions' details, one per line
	bodyExcerpt  string // a failed step's response opening, for the report
}

// methodColor is the dot color Postman gives each HTTP method.
func methodColor(method string) gfx.Color {
	switch method {
	case "GET":
		return gfx.RGB24(0x2ea44f)
	case "POST":
		return gfx.RGB24(0xe8862e)
	case "PUT":
		return gfx.RGB24(0x3b82d6)
	case "PATCH":
		return gfx.RGB24(0x18a8a0)
	case "DELETE":
		return gfx.RGB24(0xe5484d)
	}
	return gfx.RGB24(0x8b8f98)
}

// dotIcon is a filled circle in a 24-unit view box: the marker beside each
// HTTP method in the select's trigger and options.
func dotIcon(color gfx.Color) gfx.Icon {
	const k = 0.55228 // a circle is four cubic Béziers
	const cx, r = float32(12), float32(6)
	return gfx.Icon{
		ViewBox: 24,
		Layers: []gfx.IconLayer{{
			Fill: color,
			Commands: []gfx.PathCommand{
				gfx.MoveTo(cx, cx-r),
				gfx.CubicTo(cx+k*r, cx-r, cx+r, cx-k*r, cx+r, cx),
				gfx.CubicTo(cx+r, cx+k*r, cx+k*r, cx+r, cx, cx+r),
				gfx.CubicTo(cx-k*r, cx+r, cx-r, cx+k*r, cx-r, cx),
				gfx.CubicTo(cx-r, cx-k*r, cx-k*r, cx-r, cx, cx-r),
				gfx.ClosePath(),
			},
		}},
	}
}

// methodIcons is one dot per httpMethods entry, built once: icons are
// immutable values, so a paint allocates nothing.
var methodIcons = func() []gfx.Icon {
	icons := make([]gfx.Icon, len(httpMethods))
	for i, method := range httpMethods {
		icons[i] = dotIcon(methodColor(method))
	}
	return icons
}()

func newModel() *model {
	data := loadStore()
	m := &model{
		sidebar:   "收藏",
		connType:  "WebSocket",
		splitSide: ui.SplitterState{Pos: 240},
		split:     ui.SplitterState{Pos: 320},
	}
	if dataPath == "" { // tests may have pinned a throwaway store already
		dataPath = loadLocationOverride() // the user's chosen directory survives restarts
	}
	m.runEff = ui.NewEffectKeyed[httpResult, *outgoing](func(ctx context.Context, o *outgoing) (httpResult, error) {
		return doRequest(ctx, o)
	}).Sequential()
	m.updateEff = ui.NewEffectKeyed[updateInfo, int](func(ctx context.Context, _ int) (updateInfo, error) {
		return fetchUpdate(ctx)
	})
	m.dlEff = ui.NewEffectKeyed[dlResult, string](func(ctx context.Context, _ string) (dlResult, error) {
		return downloadUpdate(ctx, m.dlInfo)
	})
	m.collTree.Node = m.collNodeAt
	m.collNodeFn, m.collLabelFn, m.collContentFn = m.collNodeAt, m.collLabelAt, m.collRowContent
	m.jsonNodeFn, m.jsonLabelFn, m.jsonContentFn = m.jsonNodeAt, m.jsonLabelAt, m.jsonRowContent
	m.collTree.CanDrop = m.canDropColl
	m.histList.Header = m.histIsHeader
	m.applyStore(data)
	return m
}

// applyStore takes a loaded store into the model: collections, history,
// environments, groups, the theme choice and the restored tabs. newModel calls
// it once; 更改数据目录 calls it again after switching files.
func (m *model) applyStore(data storeData) {
	m.themeIdx = min(max(data.Theme, 0), len(themePresets)-1)
	m.followSystem = data.FollowSystem
	m.theme = m.buildTheme()
	m.collections = data.Collections
	m.history = data.History
	m.timeoutSec = max(data.TimeoutSec, 0)
	m.timeoutText = strconv.Itoa(m.timeoutSec)
	for _, s := range m.history { // ids keep growing across restarts
		if s.ID > m.historySeq {
			m.historySeq = s.ID
		}
	}
	m.envSets = data.EnvSets
	if len(m.envSets) == 0 {
		m.envSets = []envSet{{Name: "默认", Vars: []kv{}}}
	}
	if m.envIndex(m.activeEnvName) < 0 {
		m.activeEnvName = m.envSets[0].Name
	}
	m.groups = data.Groups // empty folders live only here: they have no members to derive them from
	m.mockRules = data.MockRules
	m.mockPort = data.MockPort
	// the layout the last session ended on: the sidebar's page and both
	// splitter positions (values outside the panes' minimums are ignored)
	switch data.Sidebar {
	case "收藏", "历史", "环境", "Mock", "连接":
		m.sidebar = data.Sidebar
	}
	if data.SplitSide >= 180 {
		m.splitSide.Pos = float32(data.SplitSide)
	}
	if data.SplitMain >= 180 {
		m.split.Pos = float32(data.SplitMain)
	}
	m.followSystem = data.FollowSystem
	m.collapsed = map[string]bool{}
	m.collQuery, m.collQuerySeen = "", ""
	m.rebuildCollRows()
	m.rebuildHistRows()
	// The open tabs come back: the workspace is restored as it was left, or a
	// single blank tab when there is nothing to restore. The old tabs go
	// first — on a store switch their in-flight requests are cancelled with
	// them, which is what the reader asked for by moving the data away.
	m.tabs = nil
	m.tabSeq = 0
	if len(data.Tabs) > 0 {
		for _, st := range data.Tabs {
			if st.Editing < 0 || st.Editing >= len(m.collections) {
				st.Editing = -1 // the entry it pointed at is gone
			}
			m.newTab().restore(st)
		}
		m.tabIdx = min(max(data.ActiveTab, 0), len(m.tabs)-1)
	} else {
		m.newTab() // the window opens with one blank request tab
	}
}

func config(m *model) app.Config {
	cfg := app.Config{
		Title:          "ApiTool — API 调试工具",
		Width:          1120,
		Height:         740,
		MinWidth:       760,
		MinHeight:      500,
		WindowMode:     app.WindowCustomTitlebar,
		TitlebarHeight: 30,
		OnFileDrop:     m.onFileDrop,
	}
	if img, err := png.Decode(bytes.NewReader(iconPNG)); err == nil {
		if n, ok := img.(*image.NRGBA); ok && n.Bounds().Dx() == n.Bounds().Dy() {
			cfg.Icon = app.WindowIcon{Size: n.Bounds().Dx(), RGBA: n.Pix}
		}
	}
	return cfg
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-uninstall" {
		runUninstall()
		return
	}
	m := newModel()
	page := ui.NewPage(ui.PageConfig{View: m.page, Theme: &m.theme})
	cfg := page.Config(config(m))
	m.inv = cfg.Invalidator
	// 跟随系统: a system light/dark switch rebuilds the theme on this thread
	stopWatch := app.WatchSystemAppearance(func() {
		if m.followSystem {
			m.theme = m.buildTheme()
			if m.inv != nil {
				m.inv.Invalidate()
			}
		}
	})
	defer stopWatch()
	cleanupOldUpdate()
	var canvas gfx.Canvas
	err := app.RunCanvas(cfg, &canvas)
	// closing the window is the last chance to checkpoint the open tabs — a
	// user who never presses save still finds their workspace next launch
	m.persist()
	if err != nil {
		log.Fatal(err)
	}
}

func (m *model) invalidate() {
	if m.inv != nil {
		m.inv.Invalidate()
	}
}

// page declares the window. It runs again on every repaint, from the model.
func (m *model) page(c ui.C) {
	m.c = c
	theme := c.Theme()
	m.publishMockRules()
	m.drainMockHits()
	m.drainConnEvents()
	// Every tab's send effect is declared each paint, whether or not its tab
	// is on screen: stopping would cancel the request in flight. A result is
	// applied to the tab that sent it, so it waits there for its reader.
	for i := range m.tabs {
		t := m.tabs[i]
		if t.sendKey != nil {
			ui.Effect(c, t.eff, t.sendKey)
			if r, err, ok := t.eff.Take(); ok {
				m.applyResult(i, r, err)
			}
		}
	}
	if m.runKey != nil {
		ui.Effect(c, m.runEff, m.runKey)
		if r, err, ok := m.runEff.Take(); ok {
			m.advanceRun(r, err)
		}
	}
	// The update check: seq 0 is the startup check, every 检查更新 click bumps
	// the key. A startup check stays quiet unless there IS an update; a manual
	// one always reports.
	ui.Effect(c, m.updateEff, m.updateSeq)
	if info, err, ok := m.updateEff.Take(); ok {
		if err != nil {
			info.err = err.Error()
		}
		m.updateInfo = info
		if info.available {
			m.toaster.ShowAction("发现新版本 "+info.version, "点击查看详情", ui.ToastInfo, "查看详情")
		} else if m.updateSeq > 0 {
			if info.err != "" {
				m.toaster.Show("检查更新失败", info.err, ui.ToastError)
			} else {
				m.toaster.Show("已是最新版本", "当前 v"+appVersion, ui.ToastSuccess)
			}
		}
	}
	if _, acted := m.toaster.Acted(); acted {
		m.updateOpen = true
	}
	if m.dlKey != "" {
		ui.Effect(c, m.dlEff, m.dlKey)
		if b, err, ok := m.dlEff.Take(); ok {
			m.dlKey = ""
			if err != nil {
				m.toaster.Show("下载失败", err.Error(), ui.ToastError)
			} else if err := applyUpdate(b); err != nil {
				m.toaster.Show("更新失败", err.Error(), ui.ToastError)
			} else {
				m.updateReady = true
			}
		}
	}
	// The app's shortcuts: send, save, new tab, close tab, from anywhere.
	if ui.Shortcut(c, ui.Primary, "enter") {
		m.send()
	}
	if ui.Shortcut(c, ui.Primary, "s") {
		m.openSave()
	}
	if ui.Shortcut(c, ui.Primary, "t") {
		m.newRequest()
	}
	if ui.Shortcut(c, ui.Primary, "w") {
		c.After(func() { m.requestCloseTab(m.tabIdx) })
	}
	if ui.Shortcut(c, ui.Primary, "tab") {
		c.After(func() { m.cycleTab(1) })
	}
	if ui.Shortcut(c, ui.Primary|gfx.ModifierShift, "tab") {
		c.After(func() { m.cycleTab(-1) })
	}
	if ui.Shortcut(c, ui.Primary, "n") {
		m.newRequest()
	}
	ui.Column(c).Fill().Children(func() {
		leading, trailing := app.TitlebarInsets()
		ui.Row(c).Height(30).PadLeft(leading).PadRight(trailing).Items(ui.Center).MovesWindow().Children(func() {
			ui.Spacer(c).Grow(1)
			ui.Text(c, "ApiTool — API 调试工具").Muted().FontSize(12)
			ui.Row(c).Grow(1).Justify(ui.End).Items(ui.Center).Children(func() {
				// The project's home and the update check sit before the theme
				// menu: titlebar controls take their own clicks despite
				// MovesWindow.
				if ui.Button(c, "GitHub").XSmall().Ghost().Icon(icoGithub).IconOnly().Tooltip(repoURL + " — 打开项目主页").Clicked() {
					c.After(func() { _ = app.OpenURL(repoURL) })
				}
				settingsBtn := ui.Button(c, "设置").XSmall().Ghost()
				if settingsBtn.Clicked() {
					m.settingsMenuOpen = true
				}
				ui.Menu(c, settingsBtn, &m.settingsMenuOpen, func(menu *ui.MenuItems) {
					if menu.Item("更改数据目录…").Clicked() {
						c.After(func() { m.openDataDirDialog() })
					}
					if menu.Item("请求设置…").Clicked() {
						c.After(func() { m.reqSettingsOpen = true })
					}
					menu.Separator()
					if menu.Item("检查更新").Clicked() {
						c.After(func() { m.updateSeq++ })
					}
					if menu.Item("关于 " + appName).Clicked() {
						c.After(func() { m.aboutOpen = true })
					}
				})
				themeLabel := themePresets[m.themeIdx].name
				if m.followSystem {
					themeLabel = "跟随系统"
				}
				themeBtn := ui.Button(c, themeLabel).XSmall().Ghost().Tooltip("切换主题")
				if themeBtn.Clicked() {
					m.themeMenuOpen = true
				}
				ui.Menu(c, themeBtn, &m.themeMenuOpen, func(menu *ui.MenuItems) {
					if menu.Item("跟随系统").Checked(m.followSystem).Clicked() {
						m.c.After(func() { m.setFollowSystem(true) })
					}
					menu.Separator()
					for i, p := range themePresets {
						i := i
						if menu.Item(p.name).Checked(!m.followSystem && i == m.themeIdx).Clicked() {
							m.c.After(func() { m.setTheme(i) })
						}
					}
				})
			})
		})
		ui.Row(c).Fill().Children(func() {
			// Splitter panes take no Fill: Width/Height carry the state's Pos,
			// and a Fill would take the room and ignore them.
			ui.Column(c).Width(m.splitSide.Pos).Background(theme.Card).Border(1, theme.Border).Children(func() {
				m.sidebarArea(c, theme)
			})
			ui.Splitter(c, &m.splitSide).Mins(180, 360)
			ui.Column(c).Grow(1).Children(func() {
				m.requestPanel(c, theme)
				ui.Splitter(c, &m.split).Mins(180, 180)
				m.responsePanel(c, theme)
			})
		})
	})
	ui.Toasts(c, &m.toaster)
	m.saveDialog(c)
	m.groupDialog(c)
	m.envDialog(c)
	m.confirmDialog(c)
	m.importDialog(c)
	m.updateModal(c)
	m.dataDirDialog(c)
	m.varDialog(c)
	m.aboutDialog(c)
	m.deleteCollDialog(c)
	m.closeTabDialog(c)
	m.reqSettingsDialog(c)
	m.dataRunDialog(c)
	m.mockDialog(c)
	m.batchCloseDialog(c)
}

// mockEditRule is the rule the dialog edits, or nil.
func (m *model) mockEditRule() *mockRule {
	if m.mockEdit < 0 || m.mockEdit >= len(m.mockRules) {
		return nil
	}
	return &m.mockRules[m.mockEdit]
}

// addAssertionFromResponse creates a JSON-path assertion for a response row
// (expecting what the response currently carries) and opens the 断言 editor.
func (m *model) addAssertionFromResponse(row int) {
	path, _, ok := m.t().jsonPathOf(row)
	if !ok || path == "" {
		return
	}
	value := ""
	if row >= 0 && row < len(m.t().jsonRows) {
		value = m.t().jsonRows[row].jsonRawValue()
	}
	t := m.t()
	t.assertions = append(t.assertions, assertion{Kind: "json", Target: path, Value: value})
	t.reqTab = "断言"
}

// openVarDialog prefills the save-as-variable dialog from a response JSON
// row: the name comes from the node's path, the value from the node itself.
func (m *model) openVarDialog(row int) {
	path, leaf, ok := m.t().jsonPathOf(row)
	if !ok {
		return
	}
	m.varName = varNameFor(path, leaf)
	m.varValue = m.t().jsonRows[row].jsonRawValue()
	m.varEnv = m.activeEnvName
	m.varOpen = true
}

// saveEnvVar writes a variable into the active environment set, updating in
// place when the name already exists.
func (m *model) saveEnvVar(name, value string) {
	name = strings.TrimSpace(name)
	if name == "" {
		m.toaster.Show("变量名不能为空", "给变量起个名字再保存", ui.ToastError)
		return
	}
	env := m.varEnv
	if env == "" || m.envIndex(env) < 0 {
		env = m.activeEnvName
	}
	idx := m.envIndex(env)
	for i := range m.envSets[idx].Vars {
		if m.envSets[idx].Vars[i].Key == name {
			m.envSets[idx].Vars[i].Value = value
			m.persist()
			m.toaster.Show("变量已更新", "{{"+name+"}}（环境 "+env+"）", ui.ToastSuccess)
			return
		}
	}
	m.envSets[idx].Vars = append(m.envSets[idx].Vars, kv{Key: name, Value: value})
	m.persist()
	m.toaster.Show("已存入环境 "+env, "{{"+name+"}} 可在任意请求里引用", ui.ToastSuccess)
}

// applyExtractedVars merges extracted runtime variables into the ACTIVE
// environment (update in place, append new) — the runner's chain: one step's
// response feeds the next step's {{references}}.
func (m *model) applyExtractedVars(vars []kv) {
	if len(vars) == 0 {
		return
	}
	idx := m.activeEnvIndex()
	for _, v := range vars {
		applied := false
		for i := range m.envSets[idx].Vars {
			if m.envSets[idx].Vars[i].Key == v.Key {
				m.envSets[idx].Vars[i].Value = v.Value
				applied = true
				break
			}
		}
		if !applied {
			m.envSets[idx].Vars = append(m.envSets[idx].Vars, v)
		}
	}
	m.persist()
}

// openDataDirDialog opens the switch dialog with nothing chosen yet: the
// location comes from the folder picker or the 恢复默认位置 button.
func (m *model) openDataDirDialog() {
	m.dataDirNew = ""
	m.dataDirOpen = true
}

// switchDataDir points the store at dir and reloads everything from it. The
// current state is checkpointed into the old location first, and the pointer
// file makes the choice survive restarts. An empty dir restores the default.
func (m *model) switchDataDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = storePath() // back to the default location
	}
	if !strings.HasSuffix(strings.ToLower(dir), ".json") {
		dir = filepath.Join(dir, "data.json") // the dialog asks for a directory
	}
	if dir == storeFile() {
		return nil
	}
	m.persist() // checkpoint into the old location
	if dir == storePath() {
		saveLocationOverride("")
	} else {
		saveLocationOverride(dir)
	}
	dataPath = dir
	m.applyStore(loadStore())
	return nil
}

// plainNotes strips the Markdown a release body is written in down to what a
// Paragraph can show, and caps its length.
func plainNotes(notes string, limit int) string {
	var lines []string
	for _, line := range strings.Split(notes, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "#")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.TrimSpace(line)
		if line == "" {
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				continue
			}
		}
		lines = append(lines, line)
	}
	out := strings.Join(lines, "\n")
	if runes := []rune(out); len(runes) > limit {
		out = string(runes[:limit]) + "…"
	}
	return out
}

// applyCurlImport fills the editor from a parsed cURL command; a save then
// stores it like any new request.
func (m *model) applyCurlImport(req curlRequest) {
	m.newRequest()
	m.t().method = req.method
	m.t().url = req.url
	m.t().params = append([]kv(nil), req.params...)
	m.t().headers = append([]kv(nil), req.headers...)
	m.t().body = req.body
	m.t().bodyType = req.bodyType
	if m.t().bodyType == "" {
		m.t().bodyType = "none"
	}
	m.t().formFields = append([]formField(nil), req.formFields...)
	m.t().followRedirects = req.followRedirects
	m.t().checkBodyJSON()
}

// emptyState paints a centered icon badge over a title and a hint, for the
// lists and panels that start out empty.
func emptyState(c ui.C, theme *ui.Theme, glyph gfx.Icon, title, hint string) {
	ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
		ui.Row(c).Size(44, 44).Radius(22).Background(theme.Muted).Center().Children(func() {
			ui.Icon(c, glyph)
		})
		ui.Text(c, title).FontSize(14)
		ui.Text(c, hint).Muted().FontSize(12)
	})
}

// collectionExport is the portable JSON document of a collection backup: the
// folders (as paths) and the saved requests.
type collectionExport struct {
	Version     int            `json:"version"`
	App         string         `json:"app"`
	Groups      []string       `json:"groups"`
	Collections []savedRequest `json:"collections"`
}

// exportCollectionsJSON builds the portable document for the folders and the
// saved requests.
func (m *model) exportCollectionsJSON() []byte {
	doc := collectionExport{
		Version:     1,
		App:         "apitool",
		Groups:      m.groupNames(),
		Collections: append([]savedRequest(nil), m.collections...),
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return b
}

// importCollectionsJSON merges an exported document: folders that do not exist
// yet are appended, every request is added, and the counts are returned.
func (m *model) importCollectionsJSON(data []byte) (int, int, int, error) {
	var doc collectionExport
	if err := json.Unmarshal(data, &doc); err != nil {
		return 0, 0, 0, err
	}
	// a foreign JSON (a Postman export, anything) unmarshals vacuously into
	// the export shape: require our own markers before accepting it
	if doc.Version == 0 && doc.App == "" && len(doc.Collections) == 0 && len(doc.Groups) == 0 {
		return 0, 0, 0, errors.New("不是有效的集合备份")
	}
	newGroups, added, updated := 0, 0, 0
	existing := map[string]bool{}
	for _, g := range m.groupNames() {
		existing[g] = true
	}
	for _, g := range doc.Groups {
		if g != "" && !existing[g] {
			existing[g] = true
			m.groups = append(m.groups, g)
			newGroups++
		}
	}
	for _, s := range doc.Collections {
		if s.Group != "" && !existing[s.Group] {
			existing[s.Group] = true
			m.groups = append(m.groups, s.Group)
			newGroups++
		}
		match := matchCollection(s)
		replaced := false
		for i := range m.collections {
			if match(m.collections[i]) {
				id := m.collections[i].ID
				m.collections[i] = s
				m.collections[i].ID = id
				replaced = true
				break
			}
		}
		if replaced {
			updated++
		} else {
			m.collections = append(m.collections, s)
			added++
		}
	}
	m.rebuildCollRows()
	m.persist()
	return newGroups, added, updated, nil
}

// importCollectionsDialog offers the file picker for a collection backup.
// onFileDrop routes files dragged onto the window: collection and Postman JSON
// imports itself, a CSV preloads the data-driven run, anything else gets a
// hint. The driver dispatches drop events on the window thread. The result
// carries Repaint — without it the painter skips the frame and the toast the
// drop scheduled never renders.
func (m *model) onFileDrop(ev gfx.FileDropEvent) gfx.EventResult {
	if ev.Phase != gfx.FileDropDrop {
		return gfx.EventResult{}
	}
	for _, path := range ev.Paths {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json":
			data, err := os.ReadFile(path)
			if err != nil {
				m.toaster.Show("读取失败", err.Error(), ui.ToastError)
				continue
			}
			// whichever shape parses first wins: Postman's collection and
			// environment exports are recognized by their shape, our backup
			// requires its own markers
			if _, perr := parsePostmanFile(data, filepath.Base(path)); perr == nil {
				m.importPostmanFiles([]string{path})
				continue
			}
			if _, _, _, jerr := m.importCollectionsJSON(data); jerr == nil {
				m.importCollectionsFromFile(path)
				continue
			}
			m.toaster.Show("无法导入", filepath.Base(path)+" 不是集合备份或 Postman 导出", ui.ToastError)
		case ".csv":
			data, err := os.ReadFile(path)
			if err != nil {
				m.toaster.Show("读取失败", err.Error(), ui.ToastError)
				continue
			}
			cols, rows, err := parseCSV(data)
			if err != nil || len(rows) == 0 {
				m.toaster.Show("CSV 解析失败", "除表头外没有数据行", ui.ToastError)
				continue
			}
			m.dataRunFile, m.dataRunCols, m.dataRunRows = filepath.Base(path), cols, rows
			m.toaster.Show("CSV 已就绪", fmt.Sprintf("%s：%d 行 × %d 列，右键接口选「数据驱动运行…」即可使用", m.dataRunFile, len(rows), len(cols)), ui.ToastSuccess)
		default:
			m.toaster.Show("暂不支持", filepath.Base(path)+"：拖入 .json（集合/Postman）或 .csv（数据驱动）", ui.ToastInfo)
		}
	}
	return gfx.EventResult{Handled: true, Repaint: true}
}

func (m *model) importCollectionsDialog() {
	files, err := app.OpenFiles(app.OpenFileOptions{
		Title:   "导入集合",
		Filters: []app.FileFilter{{Name: "JSON", Pattern: "*.json"}},
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导入失败", err.Error(), ui.ToastError)
		return
	}
	if len(files) == 0 {
		return
	}
	m.importCollectionsFromFile(files[0])
}

// importPostmanFiles absorbs Postman exports: collections become collection
// entries with their folder tree, environment exports become env sets (same
// name = overwritten), and the result lands in the store.
func (m *model) importPostmanFiles(paths []string) {
	var res pmResult
	imported := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			m.toaster.Show("读取失败", path, ui.ToastError)
			continue
		}
		part, err := parsePostmanFile(data, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
		if err != nil {
			m.toaster.Show("导入失败", path+": "+err.Error(), ui.ToastError)
			continue
		}
		res.collections = append(res.collections, part.collections...)
		for _, g := range part.groups {
			if !containsString(res.groups, g) {
				res.groups = append(res.groups, g)
			}
		}
		res.envSets = append(res.envSets, part.envSets...)
		imported++
	}
	if imported == 0 {
		return
	}
	added, updated := m.importPostmanResult(res)
	m.toaster.Show("导入完成", fmt.Sprintf("%d 个文件：新增 %d、更新 %d、环境 %d", imported, added, updated, len(res.envSets)), ui.ToastSuccess)
}

// importPostmanResult merges a parsed Postman export into the store: a group
// that does not exist is added, an entry with the same name/folder/method/URL
// updates the one that is there (a re-import never duplicates), and an env
// set with the same name is overwritten.
// matchCollection finds the collection entry a re-import updates: the same
// name, folder, method and URL is the same interface, however many times its
// export lands here.
func matchCollection(s savedRequest) func(savedRequest) bool {
	return func(e savedRequest) bool {
		return e.Name == s.Name && e.Group == s.Group && e.Method == s.Method && e.URL == s.URL
	}
}

func (m *model) importPostmanResult(res pmResult) (added, updated int) {
	for _, g := range res.groups {
		if !containsString(m.groups, g) {
			m.groups = append(m.groups, g)
		}
	}
	for _, s := range res.collections {
		match := matchCollection(s)
		replaced := false
		for i := range m.collections {
			if match(m.collections[i]) {
				id := m.collections[i].ID // the entry keeps its identity
				m.collections[i] = s
				m.collections[i].ID = id
				replaced = true
				break
			}
		}
		if replaced {
			updated++
		} else {
			m.collections = append(m.collections, s)
			added++
		}
	}
	for _, es := range res.envSets {
		if idx := m.envIndex(es.Name); idx >= 0 {
			m.envSets[idx].Vars = es.Vars
		} else {
			m.envSets = append(m.envSets, es)
		}
	}
	m.rebuildCollRows()
	m.persist()
	return added, updated
}

// importPostmanDialog picks Postman exports (collections or environments)
// and hands them to the importer.
func (m *model) importPostmanDialog() {
	files, err := app.OpenFiles(app.OpenFileOptions{Title: "选择 Postman 导出文件"})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			m.toaster.Show("打开失败", err.Error(), ui.ToastError)
		}
		return
	}
	if len(files) > 0 {
		m.importPostmanFiles(files)
	}
}

// importCollectionsFromFile reads a collection backup and merges it.
func (m *model) importCollectionsFromFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		m.toaster.Show("导入失败", err.Error(), ui.ToastError)
		return
	}
	newGroups, added, updated, err := m.importCollectionsJSON(data)
	if err != nil {
		m.toaster.Show("导入失败", "文件不是有效的集合备份", ui.ToastError)
		return
	}
	m.toaster.Show("已导入", fmt.Sprintf("新增 %d · 更新 %d · 分组 %d", added, updated, newGroups), ui.ToastSuccess)
}

// exportCollectionsToFile offers a save picker and writes the document there.
func (m *model) exportCollectionsToFile() {
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "导出集合",
		SuggestedName:    "apitool-collections.json",
		DefaultExtension: ".json",
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	if err := os.WriteFile(path, m.exportCollectionsJSON(), 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已导出", path, ui.ToastSuccess)
}

// addRow paints the Postman-style + row under a key-value table: a full-width
// clickable row with a plus glyph that appends an entry.
func addRow(c ui.C, theme *ui.Theme, label string, add func()) {
	row := ui.Row(c).PadX(4).PadY(6).Gap(8).Items(ui.Center).
		Hit(ui.ID(c), label).
		Radius(theme.Metrics.RadiusControl).
		Hover(ui.Look{}.Background(theme.Hover)).
		Children(func() {
			ui.Icon(c, icoPlus)
			ui.Text(c, label).FontSize(13)
		})
	if row.Clicked() {
		c.After(add)
	}
}

// ---- actions ----

// setTheme applies preset i and remembers the choice; it leaves 跟随系统.
func (m *model) setTheme(i int) {
	if i < 0 || i >= len(themePresets) || (!m.followSystem && i == m.themeIdx) {
		return
	}
	m.followSystem = false
	m.themeIdx = i
	m.theme = m.buildTheme()
	m.persist()
	m.invalidate()
}

// setFollowSystem lets the system's light/dark look pick the theme.
func (m *model) setFollowSystem(on bool) {
	if m.followSystem == on {
		return
	}
	m.followSystem = on
	m.theme = m.buildTheme()
	m.persist()
	m.invalidate()
}

// buildTheme resolves the model's theme: the chosen preset, or the system's
// light/dark look while 跟随系统 is on. Read per paint through c.Theme().
func (m *model) buildTheme() ui.Theme {
	if m.followSystem {
		if app.SystemAppearance() == app.AppearanceDark {
			return ui.DarkTheme()
		}
		return ui.LightTheme()
	}
	return themePresets[min(max(m.themeIdx, 0), len(themePresets)-1)].build()
}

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
	m.rebuildHistRows()
	m.persist()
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
	// the response's status lands in the history entry this tab created
	if t.histID != 0 {
		for hi := range m.history {
			if m.history[hi].ID == t.histID {
				m.history[hi].Status = r.Status
				m.history[hi].Ms = r.Elapsed.Milliseconds()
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

const (
	maxTreeBytes = 10 << 20 // responses past this skip the JSON tree
	maxTextLines = 2000     // text-view lines shown before truncation
)

func (m *model) copyCode(lang string) {
	code := generateCode(lang, m.buildOutgoing(), m.t().followRedirects)
	_ = app.SetClipboardText(code)
	m.toaster.Show("已复制", langLabel(lang)+" 代码已复制到剪贴板", ui.ToastSuccess)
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

// persist writes the whole store, open tabs included: every collection
// mutation, send and save checkpoints the workspace, and RunCanvas's caller
// persists once more when the window closes.
func (m *model) persist() {
	tabs := make([]savedTab, len(m.tabs))
	for i, t := range m.tabs {
		tabs[i] = t.snapshot()
	}
	saveStore(storeData{
		Collections:  m.collections,
		History:      m.history,
		Groups:       m.groups,
		EnvSets:      m.envSets,
		ActiveEnv:    m.activeEnvName,
		Tabs:         tabs,
		ActiveTab:    m.tabIdx,
		Theme:        m.themeIdx,
		TimeoutSec:   m.timeoutSec,
		MockRules:    m.mockRules,
		MockPort:     m.mockPort,
		Sidebar:      m.sidebar,
		SplitSide:    int(m.splitSide.Pos),
		SplitMain:    int(m.split.Pos),
		FollowSystem: m.followSystem,
	})
}

// newRequest opens a fresh tab; the one behind keeps what it held, so an
// in-progress request is never lost by Ctrl+N or the 新建 button.
func (m *model) newRequest() {
	m.openTab()
}

// ---- helpers ----

func allIndices(n int) []int {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	return idx
}

func removeKV(items *[]kv, i int) {
	if i < 0 || i >= len(*items) {
		return
	}
	*items = append((*items)[:i], (*items)[i+1:]...)
}

func formatSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
