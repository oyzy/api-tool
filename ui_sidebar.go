package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// drainMockHits moves the mock server's hits into the visible log; the page
// runs it every paint. Only the window thread appends to mockHitsLog.
func (m *model) drainMockHits() {
	for {
		select {
		case h, ok := <-m.mockHits:
			if !ok {
				return
			}
			m.mockHitsLog = append(m.mockHitsLog, h)
			if len(m.mockHitsLog) > 50 {
				m.mockHitsLog = m.mockHitsLog[len(m.mockHitsLog)-50:]
			}
		default:
			return
		}
	}
}

func (m *model) sidebarArea(c ui.C, theme *ui.Theme) {
	ui.Column(c).Fill().Children(func() {
		ui.Tabs(c, &m.sidebar, []string{"收藏", "历史", "环境", "Mock", "连接"}, nil)
		switch m.sidebar {
		case "收藏":
			m.collectionList(c, theme)
		case "历史":
			m.historyList(c, theme)
		case "环境":
			m.envPanel(c, theme)
		case "Mock":
			m.mockPanel(c, theme)
		case "连接":
			m.connPanel(c, theme)
		}
	})
}

// importMenu declares the import menu off its anchor (shared by the main
// toolbar and the fresh-install toolbar).
func (m *model) importMenu(c ui.C, anchor ui.Box) {
	ui.Menu(c, anchor, &m.importMenuOpen, func(menu *ui.MenuItems) {
		if menu.Item("cURL 命令…").Clicked() {
			m.c.After(func() { m.importOpen = true })
		}
		if menu.Item("集合 JSON 文件…").Clicked() {
			m.c.After(func() { m.importCollectionsDialog() })
		}
		if menu.Item("Postman 文件…").Clicked() {
			m.c.After(func() { m.importPostmanDialog() })
		}
		if menu.Item("OpenAPI / Swagger 文件…").Clicked() {
			m.c.After(func() { m.importOpenAPIDialog() })
		}
		if menu.Item("HAR 抓包文件…").Clicked() {
			m.c.After(func() { m.importHARDialog() })
		}
	})
}

func (m *model) envIndex(name string) int {
	for i, e := range m.envSets {
		if e.Name == name {
			return i
		}
	}
	return -1
}

// newEnvSet appends a set and makes it the active one.
func (m *model) newEnvSet() {
	m.envSets = append(m.envSets, envSet{Name: "环境 " + strconv.Itoa(len(m.envSets)+1), Vars: []kv{}})
	m.activeEnvName = m.envSets[len(m.envSets)-1].Name
	m.persist()
}

// openEnvDialog opens the 重命名环境 dialog for the set called old.
func (m *model) openEnvDialog(old string) {
	m.envOld = old
	m.envName = old
	m.envOpen = true
}

// confirmEnvDialog applies the rename: the active environment follows the new
// name, duplicates are rejected.
func (m *model) confirmEnvDialog() {
	name := strings.TrimSpace(m.envName)
	if name == "" {
		m.toaster.Show("缺少名称", "请输入环境名称", ui.ToastError)
		return
	}
	i := m.envIndex(m.envOld)
	if i < 0 {
		m.envOpen = false
		return
	}
	if name != m.envOld {
		for j, e := range m.envSets {
			if j != i && e.Name == name {
				m.toaster.Show("已有同名环境", name, ui.ToastError)
				return
			}
		}
		m.envSets[i].Name = name
		if m.activeEnvName == m.envOld {
			m.activeEnvName = name
		}
	}
	m.envOpen = false
	m.persist()
	m.toaster.Show("已重命名", name, ui.ToastSuccess)
}

// histRow is one visible row of the history list: a date heading or one
// history entry.
type histRow struct {
	header bool
	label  string
	idx    int
}

// histDay sorts a saved timestamp into its heading: 今天, 昨天, or the date.
// Entries saved before the timestamps carried a date show as 更早.
func histDay(ts string) string {
	if len(ts) < 10 || ts[4] != '-' {
		return "更早"
	}
	switch day := ts[:10]; day {
	case time.Now().Format("2006-01-02"):
		return "今天"
	case time.Now().AddDate(0, 0, -1).Format("2006-01-02"):
		return "昨天"
	default:
		return day
	}
}

// histTime is the clock part of a saved timestamp.
func histTime(ts string) string {
	if len(ts) > 10 {
		return ts[11:]
	}
	return ts
}

// rebuildHistRows flattens the history into rows, a heading before each day.
// A non-empty history query keeps only entries whose URL, name or method
// matches it (case-insensitive); the day headings follow the filtered rows.
func (m *model) rebuildHistRows() {
	m.histRows = m.histRows[:0]
	q := strings.ToLower(strings.TrimSpace(m.histQuery))
	label := ""
	for i, s := range m.history {
		if m.histFailOnly && (s.Status == 0 || s.Status < 400) {
			continue // 只看失败 hides successes and in-flight entries
		}
		if q != "" {
			hay := strings.ToLower(s.Name + " " + s.URL + " " + s.Method)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		if d := histDay(s.Time); d != label {
			label = d
			m.histRows = append(m.histRows, histRow{header: true, label: d})
		}
		m.histRows = append(m.histRows, histRow{idx: i})
	}
}

func (m *model) histIsHeader(i int) bool {
	return i >= 0 && i < len(m.histRows) && m.histRows[i].header
}

func (m *model) historyList(c ui.C, theme *ui.Theme) {
	if m.histQuery != m.histQuerySeen {
		m.histQuerySeen = m.histQuery
		m.rebuildHistRows()
	}
	if len(m.history) == 0 {
		emptyState(c, theme, icoClock, "暂无历史", "发送请求后，在这里回看每一次调用")
		return
	}
	ui.Row(c).Gap(8).PadX(10).Items(ui.Center).Children(func() {
		ui.TextField(c, &m.histQuery, "搜索", "URL、方法").Grow(1).Icon(icoSearch)
		if ui.Button(c, "清空历史").Small().Ghost().Icon(icoTrash).IconOnly().Tooltip("清空全部历史").Clicked() {
			m.confirmOpen = true
		}
	})
	ui.Row(c).PadX(10).Children(func() {
		if ui.Checkbox(c, &m.histFailOnly, "只看失败").Tooltip("只显示状态码 4xx/5xx 的请求").Changed() {
			m.rebuildHistRows()
		}
	})
	if len(m.histRows) == 0 {
		if m.histFailOnly {
			ui.Text(c, "没有失败的历史记录").Muted().FontSize(12).PadX(10)
		} else {
			ui.Text(c, "没有匹配“"+m.histQuery+"”的历史记录").Muted().FontSize(12).PadX(10)
		}
		return
	}
	ui.List(c, &m.histList, len(m.histRows), func(row ui.ListRow) {
		h := m.histRows[row.Index]
		if h.header {
			row.Element.PadX(10).PadY(8).Background(theme.Muted).Children(func() {
				ui.Text(row.C, h.label).FontSize(12).Bold()
			})
			return
		}
		s := m.history[h.idx]
		var label ui.Box
		row.Element.PadX(10).PadY(6).Children(func() {
			// two stacked lines: the method and the clock — the two facts you
			// scan for — over the URL, which is what tells entries apart
			ui.Column(row.C).Gap(4).Children(func() {
				ui.Row(row.C).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(row.C, s.Method).Mono().FontSize(11).Color(methodColor(s.Method))
					if s.Status > 0 {
						ui.Text(row.C, strconv.Itoa(s.Status)).Mono().FontSize(11).Color(statusCodeColor(s.Status, theme))
					}
					if s.Ms > 0 {
						ui.Text(row.C, strconv.FormatInt(s.Ms, 10)+" ms").Mono().FontSize(11).Muted()
					}
					ui.Spacer(row.C).Grow(1)
					ui.Text(row.C, histTime(s.Time)).Mono().FontSize(11).Muted()
				})
				label = ui.Text(row.C, s.URL).FontSize(12).Ellipsis().LabelFor(m.histList.RowID(row.Index))
			})
		})
		if !label.Valid() {
			return
		}
		ui.ContextMenu(row.C, label, func(menu *ui.MenuItems) {
			if menu.Item("打开").Icon(icoFolder).Clicked() {
				i := h.idx
				m.c.After(func() { m.loadHistory(i) })
			}
			if menu.Item("保存到收藏").Icon(icoFolder).Clicked() {
				i := h.idx
				m.c.After(func() {
					m.loadHistory(i)
					m.openSave()
				})
			}
			menu.Separator()
			if menu.Item("删除").Icon(icoTrash).Destructive().Clicked() {
				i := h.idx
				m.c.After(func() { m.deleteHistoryEntry(i) })
			}
		})
	}).Label("历史列表").Grow(1)
	if row, ok := m.histList.Submitted(); ok {
		if row >= 0 && row < len(m.histRows) && !m.histRows[row].header {
			i := m.histRows[row].idx
			c.After(func() { m.loadHistory(i) })
		}
	}
}

// deleteHistoryEntry removes one history entry.
func (m *model) deleteHistoryEntry(i int) {
	if i < 0 || i >= len(m.history) {
		return
	}
	m.history = append(m.history[:i], m.history[i+1:]...)
	m.rebuildHistRows()
	m.persist()
}

// clearHistory wipes every history entry.
func (m *model) clearHistory() {
	m.history = nil
	m.rebuildHistRows()
	m.persist()
}

func (m *model) envPanel(c ui.C, theme *ui.Theme) {
	idx := m.activeEnvIndex()
	ui.Column(c).Grow(1).Gap(8).PadX(10).Children(func() {
		ui.Paragraph(c, "URL、参数、请求头与请求体里用 {{名称}} 引用变量；{{$timestamp}}、{{$uuid}}、{{$randomInt(1,999)}}、{{$randomString(8)}} 每次发送都是新值。", 3).Muted().FontSize(12)
		// The env is managed here: the ⋯ menu makes, renames, exports or
		// deletes the set this tab is editing. The row itself must not grow —
		// it would split the tab's height with the table below.
		ui.Row(c).Items(ui.Center).Children(func() {
			ui.Text(c, "正在编辑环境 "+m.envSets[idx].Name).Grow(1).FontSize(13).Ellipsis()
			more := ui.Button(c, "环境操作").Small().Ghost().Icon(icoMore).IconOnly().Tooltip("新建、重命名、导出或删除环境")
			if more.Clicked() {
				m.envMenuOpen = true
			}
			ui.Menu(c, more, &m.envMenuOpen, func(menu *ui.MenuItems) {
				if menu.Item("新建环境").Icon(icoPlus).Clicked() {
					m.c.After(func() { m.newEnvSet() })
				}
				if menu.Item("重命名环境").Icon(icoPencil).Clicked() {
					i := m.activeEnvIndex()
					m.c.After(func() { m.openEnvDialog(m.envSets[i].Name) })
				}
				menu.Separator()
				if menu.Item("导出环境").Icon(icoDownload).Clicked() {
					i := m.activeEnvIndex()
					m.c.After(func() { m.exportEnvSet(i) })
				}
				if menu.Item("删除环境").Icon(icoTrash).Destructive().Disabled(len(m.envSets) <= 1).Clicked() {
					i := m.activeEnvIndex()
					m.c.After(func() { m.deleteEnvSet(i) })
				}
			})
		})
		envs := m.envSets[idx].Vars
		ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
			ui.Row(c).PadX(10).PadY(7).Gap(4).Background(theme.Muted).Children(func() {
				ui.Text(c, "名称").Muted().FontSize(12).Grow(1)
				ui.Text(c, "值").Muted().FontSize(12).Grow(1)
				ui.Text(c, "").Width(32)
			})
			if len(envs) == 0 {
				ui.Row(c).Pad(14).Center().Children(func() {
					ui.Text(c, "还没有变量。发送请求后，勾选「存变量」的断言会自动把响应值写进来；也可点下方「添加变量」手动维护。").Muted().FontSize(12)
				})
			}
			ui.List(c, &m.envList, len(envs), func(row ui.ListRow) {
				i := row.Index
				row.Element.PadX(10).PadY(3).Gap(4).Children(func() {
					ui.TextField(row.C, &envs[i].Key, "名称", "").Grow(1)
					ui.TextField(row.C, &envs[i].Value, "值", "").Grow(1)
					if ui.Button(row.C, "删除").Small().Ghost().Icon(icoTrash).IconOnly().Width(32).Tooltip("删除").
						Opacity(0).StateFrom(row.Element).Hover(ui.Look{}.Opacity(1)).Transition().Clicked() {
						c.After(func() { removeKV(&m.envSets[idx].Vars, i) })
					}
				})
			}).Label("环境变量").Grow(1)
			addRow(c, theme, "添加变量", func() { m.envSets[idx].Vars = append(m.envSets[idx].Vars, kv{}) })
		})
	})
}

// mockPanel manages the built-in mock server: its port, the on/off switch and
// the canned rules it serves.
func (m *model) mockPanel(c ui.C, theme *ui.Theme) {
	ui.Column(c).Grow(1).Gap(8).PadX(10).Children(func() {
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(c, &m.mockPortText, "端口", strconv.Itoa(mockDefaultPort)).Width(110)
			ui.Spacer(c)
			if m.mockOn {
				if ui.Button(c, "停止").Small().Clicked() {
					m.stopMockServer()
				}
			} else if ui.Button(c, "启动").Small().Clicked() {
				if p, err := strconv.Atoi(strings.TrimSpace(m.mockPortText)); err == nil && p > 0 && p < 65536 {
					m.mockPort = p
				} else {
					m.mockPort = 0
				}
				m.startMockServer()
			}
		})
		if m.mockStartErr != "" {
			ui.Text(c, "启动失败："+m.mockStartErr).FontSize(12).Color(theme.Danger)
		}
		if m.mockOn {
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, m.mockAddr()).Mono().FontSize(12).Grow(1).Ellipsis()
				if ui.Button(c, "复制地址").Small().Ghost().Icon(icoCopy).IconOnly().Tooltip("复制 Mock 地址").Clicked() {
					_ = app.SetClipboardText(m.mockAddr())
					m.toaster.Show("已复制", m.mockAddr(), ui.ToastSuccess)
				}
			})
			ui.Text(c, "请求 地址 + 规则路径，即返回该规则的状态码和响应体。").Muted().FontSize(12)
		}
		ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
			if len(m.mockRules) == 0 {
				ui.Row(c).Pad(14).Center().Children(func() {
					ui.Text(c, "还没有规则。点下方「添加规则」，请求命中路径即返回设定响应。").Muted().FontSize(12)
				})
			}
			ui.List(c, &m.mockList, len(m.mockRules), func(row ui.ListRow) {
				i := row.Index
				ru := &m.mockRules[i]
				// two stacked lines: the narrow sidebar cannot fit method, path,
				// status and two buttons side by side — and row.Element is a
				// Row, so the stack needs an explicit Column
				row.Element.PadX(10).PadY(3).Children(func() {
					ui.Column(row.C).Gap(4).Children(func() {
						ui.Row(row.C).Gap(4).Items(ui.Center).Children(func() {
							if ui.Checkbox(row.C, &ru.Enabled, "").Self(ui.Center).Tooltip("启用或停用这一条").Changed() {
								m.persist()
							}
							ui.Text(row.C, ru.Method).Mono().FontSize(11).Color(methodColor(ru.Method)).Width(40)
							ui.Text(row.C, mockStatusText(ru.Status)).Mono().FontSize(11).Muted()
							ui.Spacer(row.C).Grow(1)
							if ui.Button(row.C, "编辑").Small().Ghost().Icon(icoPencil).IconOnly().Width(32).Tooltip("编辑状态码与响应体").Clicked() {
								idx := i
								c.After(func() { m.openMockDialog(idx) })
							}
							if ui.Button(row.C, "删除").Small().Ghost().Icon(icoTrash).IconOnly().Width(32).Tooltip("删除").
								Opacity(0).StateFrom(row.Element).Hover(ui.Look{}.Opacity(1)).Transition().Clicked() {
								idx := i
								c.After(func() { m.removeMockRule(idx) })
							}
						})
						ui.TextField(row.C, &ru.Path, "路径", "/api/...").Grow(1)
					})
				})
			}).Label("Mock 规则").Grow(1)
			addRow(c, theme, "添加规则", func() { m.addMockRule() })
		})
		if m.mockOn || len(m.mockHitsLog) > 0 {
			ui.Column(c).MaxHeight(170).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
				ui.Row(c).PadX(10).PadY(7).Gap(4).Background(theme.Muted).Children(func() {
					ui.Text(c, fmt.Sprintf("命中记录 %d", len(m.mockHitsLog))).Muted().FontSize(12).Grow(1)
					if ui.Button(c, "清空命中").Small().Ghost().Icon(icoTrash).IconOnly().Tooltip("清空命中记录").Clicked() {
						m.mockHitsLog = nil
					}
				})
				if len(m.mockHitsLog) == 0 {
					ui.Row(c).Pad(12).Center().Children(func() {
						ui.Text(c, "服务运行期间，每个请求都会记在这里；未匹配的请求标红。").Muted().FontSize(12)
					})
				}
				for i := len(m.mockHitsLog) - 1; i >= 0; i-- { // newest first
					h := m.mockHitsLog[i]
					color, note := theme.Success, ""
					if !h.Matched {
						color, note = theme.Danger, " 无规则"
					}
					ui.Row(c).Gap(8).Items(ui.Center).PadY(2).Children(func() {
						ui.Text(c, h.At).Mono().FontSize(11).Muted()
						ui.Text(c, h.Method).Mono().FontSize(11).Color(methodColor(h.Method)).Width(40)
						ui.Text(c, h.Path).FontSize(12).Grow(1).Ellipsis()
						ui.Text(c, strconv.Itoa(h.Status)+note).Mono().FontSize(11).Color(color)
					})
				}
			})
		}
	})
}

// mockStatusText renders a rule's status: the stored text, or 200 when empty.
func mockStatusText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "200"
	}
	return s
}

// connPanel drives a WebSocket or SSE session: connect, watch the message log
// as it arrives, send text, stop.
func (m *model) connPanel(c ui.C, theme *ui.Theme) {
	ui.Column(c).Grow(1).Gap(8).PadX(10).Children(func() {
		ui.Choice(c, &m.connType, connTypes, nil)
		// no Grow here: in a Column it would grow the field's height, not its
		// width — the width comes from the cross-axis stretch
		ui.TextField(c, &m.connURL, "地址", "ws://127.0.0.1:9000/ws")
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			label := "请求头 / 认证"
			if n := len(m.connHeaders); n > 0 {
				label = fmt.Sprintf("请求头 %d", n)
			}
			if m.connAuth.Type != "" {
				label += " · " + authTypeLabel(m.connAuth.Type)
			}
			if ui.Button(c, label).Small().Ghost().Icon(icoLock).Clicked() {
				m.connHeadersOpen = true
			}
			ui.Spacer(c).Grow(1)
			ui.Text(c, connProxyLabel(m.proxyMode, m.proxyURL)).Muted().FontSize(11).Ellipsis()
		})
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			if !m.connOn {
				if ui.Button(c, "连接").Clicked() {
					m.connConnect()
				}
				ui.Spacer(c).Grow(1)
			} else {
				if ui.Button(c, "断开").Clicked() {
					m.connClose()
				}
				ui.Text(c, "已连接").FontSize(12).Color(theme.Success)
				ui.Spacer(c).Grow(1)
			}
		})
		if m.connOn && m.connType == "WebSocket" {
			// 发送消息, not 发送: the request editor's primary button shares the
			// shorter label and wins the later-painted match
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				sent := ui.TextField(c, &m.connDraft, "消息", "输入要发送的文本").Grow(1).Submitted()
				if ui.Button(c, "发送消息").Small().Clicked() {
					sent = true
				}
				if sent {
					m.connSend()
				}
			})
		}
		ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
			ui.Row(c).PadX(10).PadY(7).Gap(4).Background(theme.Muted).Children(func() {
				ui.Text(c, fmt.Sprintf("消息记录 %d", len(m.connLog))).Muted().FontSize(12).Grow(1)
				if ui.Button(c, "清空记录").Small().Ghost().Icon(icoTrash).IconOnly().Tooltip("清空记录").Clicked() {
					m.connLog = nil
				}
			})
			if len(m.connLog) == 0 {
				ui.Row(c).Pad(14).Center().Children(func() {
					ui.Text(c, "连接后，收发的每条消息都会记录在这里。").Muted().FontSize(12)
				})
			}
			ui.Scroll(c).Grow(1).Follow(true).Children(func() {
				for _, e := range m.connLog {
					color := theme.Foreground
					switch e.Dir {
					case "发":
						color = theme.Success
					case "系":
						color = theme.MutedForeground
					}
					ui.Row(c).Gap(8).Items(ui.Center).PadY(2).Children(func() {
						ui.Text(c, e.At).Mono().FontSize(11).Muted()
						ui.Text(c, e.Dir).Mono().FontSize(11).Color(color).Width(24)
						ui.Text(c, e.Text).Mono().FontSize(12).Grow(1).Color(color)
					})
				}
			})
		})
	})
}

func (m *model) addMockRule() {
	m.mockRules = append(m.mockRules, mockRule{Method: "GET", Status: "200", Enabled: true})
	m.persist()
}

func (m *model) removeMockRule(i int) {
	if i < 0 || i >= len(m.mockRules) {
		return
	}
	m.mockRules = append(m.mockRules[:i], m.mockRules[i+1:]...)
	m.persist()
}

func (m *model) openMockDialog(i int) {
	if i < 0 || i >= len(m.mockRules) {
		return
	}
	m.mockEdit = i
	m.mockStatusDraft = m.mockRules[i].Status
	m.mockDraft = m.mockRules[i].Body
	m.mockOpen = true
}

func (m *model) applyMockDialog() {
	m.mockOpen = false
	if m.mockEdit < 0 || m.mockEdit >= len(m.mockRules) {
		return
	}
	m.mockRules[m.mockEdit].Status = strings.TrimSpace(m.mockStatusDraft)
	m.mockRules[m.mockEdit].Body = m.mockDraft
	m.persist()
}

// envSetNames lists the environment names in order, for the URL-row select.
func (m *model) envSetNames() []string {
	names := make([]string, len(m.envSets))
	for i, e := range m.envSets {
		names[i] = e.Name
	}
	return names
}

// loadHistory opens a history entry in a new tab: history is not a collection
// entry, so the tab saves as a new one.
func (m *model) loadHistory(i int) {
	if i < 0 || i >= len(m.history) {
		return
	}
	t := m.openTab()
	t.editing = -1
	t.fromHistory = true
	s := m.history[i]
	t.applySaved(s)
	t.applyStoredResponse(s)
}

// activeEnvIndex returns the index of the env set whose name matches
// activeEnvName, or 0 when nothing matches.
func (m *model) activeEnvIndex() int {
	for i, e := range m.envSets {
		if e.Name == m.activeEnvName {
			return i
		}
	}
	return 0
}

// activeEnvs returns the variables of the currently selected env set.
func (m *model) activeEnvs() []kv {
	if len(m.envSets) == 0 {
		return nil
	}
	return m.envSets[m.activeEnvIndex()].Vars
}

// deleteEnvSet removes an env set; the active one follows only when the
// deleted set was showing.
func (m *model) deleteEnvSet(i int) {
	if i < 0 || i >= len(m.envSets) || len(m.envSets) <= 1 {
		return
	}
	name := m.envSets[i].Name
	m.envSets = append(m.envSets[:i], m.envSets[i+1:]...)
	if m.activeEnvName == name {
		m.activeEnvName = m.envSets[0].Name
	}
	m.persist()
	m.toaster.Show("已删除环境", name, ui.ToastSuccess)
}

// exportEnvSet writes the environment as a Postman environment JSON — the same
// shape the import reads, so a set round-trips and can be shared with Postman
// users.
func (m *model) exportEnvSet(i int) {
	if i < 0 || i >= len(m.envSets) {
		return
	}
	set := m.envSets[i]
	values := make([]pmEnvValue, 0, len(set.Vars))
	for _, v := range set.Vars {
		values = append(values, pmEnvValue{Key: v.Key, Value: v.Value, Type: "default", Enabled: !v.Disabled})
	}
	b, err := json.MarshalIndent(struct {
		Name   string       `json:"name"`
		Values []pmEnvValue `json:"values"`
	}{Name: set.Name, Values: values}, "", "  ")
	if err != nil {
		return
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "导出环境",
		SuggestedName:    set.Name + ".postman_environment.json",
		DefaultExtension: ".json",
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return // the user dismissed the picker
		}
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已导出", path, ui.ToastSuccess)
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
