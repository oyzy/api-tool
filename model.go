package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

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
	// by name; groupAuth holds a folder's own auth (its requests inherit it
	// unless they choose their own); collRows is the flattened rows the tree
	// shows
	groups    []string
	groupAuth map[string]authConfig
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
	// revealSensitive shows Authorization/Cookie values in the response
	// headers; it is deliberately session-only and starts masked.
	revealSensitive bool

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

	// folder auth dialog: the folder being edited and the editing copy of its
	// auth config (取消 leaves the stored one alone)
	groupAuthOpen  bool
	groupAuthPath  string
	groupAuthDraft authConfig

	// clear-history confirmation
	confirmOpen bool

	// import/export menus (cURL, 集合 JSON, Postman, OpenAPI, HAR) and the
	// cURL import dialog
	importMenuOpen bool
	exportMenuOpen bool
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

	// connection settings: TLS trust and the proxy used by every send
	tlsSkipVerify    bool
	tlsCACert        string
	proxyMode        string // "auto" | "system" | "manual" | "none"
	proxyURL         string
	connSettingsOpen bool
	tlsSkipDraft     bool
	tlsCADraft       string
	proxyModeDraft   string
	proxyURLDraft    string

	// cookie session shared by every send; the manager shows and clears it
	jar           *sessionJar
	cookiesOpen   bool
	cookiesReveal bool

	// OAuth2 authorization-code flow: a browser and a loopback listener run in
	// an effect; oauthBusy paints the waiting state on the auth panel.
	oauthFlow    *ui.EffectState[oauthGrantResult, oauthFlowKey]
	oauthFlowKey *oauthFlowKey
	oauthSeq     int
	oauthBusy    bool

	// collection runner settings (persisted) and the current run's retry and
	// iteration bookkeeping
	runIterations     int
	runDelayMs        int
	runRetries        int
	runStopOnFail     bool
	runSettingsOpen   bool
	runIterText       string
	runDelayText      string
	runRetryText      string
	runReportMenuOpen bool
	runAttempt        int
	runIters          int
	runNote           string // while retrying: which step failed and which try this is

	// history snapshot settings (the live values are persisted)
	historyKeep         int  // newest entries that keep a response; 0 = 50
	historyBodyKiB      int  // body bytes kept per entry, in KiB; 0 = 128
	historySkipHeaders  bool // do not store response headers
	historySkipBody     bool // do not store response bodies
	historyNoRedact     bool // store Authorization/Cookie verbatim
	historySettingsOpen bool
	historyKeepText     string
	historyBodyText     string
	historySaveHeaders  bool
	historySaveBody     bool
	historyRedact       bool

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

	// the handshake's auth and extra headers; the dialog edits them, so the
	// sidebar stays compact. They are session-only like the URL and type.
	connAuth        authConfig
	connHeaders     []kv
	connHeaderList  ui.ListState
	connHeadersOpen bool
	connBulkEdit    string
	connBulkText    string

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
// and iteration it runs with (row -1 is a plain run without data).
type runStep struct {
	idx, row, iter int
}

type runResult struct {
	name         string
	row          int // the data row this step ran with, -1 = plain run
	iter         int // the iteration this step ran in, 0 = first
	attempts     int // how many tries the step took (1 = no retry)
	status       int
	elapsed      time.Duration
	ok           bool
	err          string
	assertTotal  int
	assertFailed int
	assertDetail string // the failed assertions' details, one per line
	bodyExcerpt  string // a failed step's response opening, for the report
}

func newModel() *model {
	data := loadStore()
	m := &model{
		sidebar:   "收藏",
		connType:  "WebSocket",
		splitSide: ui.SplitterState{Pos: 240},
		split:     ui.SplitterState{Pos: 320},
		jar:       newSessionJar(),
	}
	if dataPath == "" { // tests may have pinned a throwaway store already
		dataPath = loadLocationOverride() // the user's chosen directory survives restarts
	}
	m.runEff = ui.NewEffectKeyed[httpResult, *outgoing](func(ctx context.Context, o *outgoing) (httpResult, error) {
		// a runner delay runs inside the effect, so it is cancellable like the
		// request itself and never blocks the paint thread
		if o.Delay > 0 {
			select {
			case <-time.After(o.Delay):
			case <-ctx.Done():
				return httpResult{}, ctx.Err()
			}
		}
		return doRequest(ctx, o)
	}).Sequential()
	m.oauthFlow = ui.NewEffectKeyed[oauthGrantResult, oauthFlowKey](func(ctx context.Context, k oauthFlowKey) (oauthGrantResult, error) {
		client, err := newHTTPClient(&outgoing{
			TLSSkipVerify: k.tlsSkipVerify,
			TLSCACert:     k.tlsCACert,
			ProxyMode:     k.proxyMode,
			ProxyURL:      k.proxyURL,
		}, k.proxyMode)
		if err != nil {
			return oauthGrantResult{}, err
		}
		return oauthAuthorize(ctx, client, k.cfg)
	})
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
	if !data.HistoryNoRedact {
		redactHistoryHeaders(m.history)
	}
	m.timeoutSec = max(data.TimeoutSec, 0)
	m.timeoutText = strconv.Itoa(m.timeoutSec)
	m.tlsSkipVerify = data.TLSSkipVerify
	m.tlsCACert = strings.TrimSpace(data.TLSCACert)
	m.proxyMode = normalizeProxyMode(data.ProxyMode)
	m.proxyURL = strings.TrimSpace(data.ProxyURL)
	m.historyKeep = min(max(data.HistoryKeep, 0), 500)
	m.historyBodyKiB = min(max(data.HistoryBodyKiB, 0), 10240)
	m.historySkipHeaders = data.HistorySkipHeaders
	m.historySkipBody = data.HistorySkipBody
	m.historyNoRedact = data.HistoryNoRedact
	m.runIterations = min(max(data.RunIterations, 1), 100)
	m.runDelayMs = min(max(data.RunDelayMs, 0), 60000)
	m.runRetries = min(max(data.RunRetries, 0), 10)
	m.runStopOnFail = data.RunStopOnFail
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
	m.groupAuth = data.GroupAuth
	if m.groupAuth == nil {
		m.groupAuth = map[string]authConfig{}
	}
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
