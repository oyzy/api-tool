package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// respRun is one kept response of a tab: the result plus the assertion
// results computed against it, so flipping between runs keeps them honest.
type respRun struct {
	res     httpResult
	asserts []assertResult
}

// statChip paints one small response stat as a quiet pill.
func statChip(c ui.C, theme *ui.Theme, text string) {
	if text == "" {
		return
	}
	ui.Row(c).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).Background(theme.Muted).Center().Children(func() {
		ui.Text(c, text).Mono().FontSize(12).Muted()
	})
}

func (m *model) responsePanel(c ui.C, theme *ui.Theme) {
	// The response, as its own card: tabs and the stats in the header, the
	// body under a divider.
	ui.Column(c).Grow(1).Pad(10).Children(func() {
		ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
			ui.Row(c).PadX(10).PadY(8).Gap(12).Items(ui.Center).Children(func() {
				ui.Tabs(c, &m.t().respTab, []string{"响应体", "响应头"}, nil).Line()
				ui.Spacer(c)
				if m.t().resp != nil {
					if m.t().resp.Err != "" {
						// a network-level failure: no status exists, so say so
						// loudly and offer the retry where the chips would sit
						ui.Row(c).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).Background(theme.Danger.WithAlpha(0.15)).Center().Children(func() {
							ui.Text(c, "请求失败").Bold().Color(theme.Danger)
						})
						if ui.Button(c, "重试").Small().Clicked() {
							c.After(func() { m.send() })
						}
					} else {
						m.statusBadge(c, theme)
						statChip(c, theme, m.t().resp.StatusText)
						statChip(c, theme, m.t().respMeta)
						if ui.Button(c, "复制响应体").Small().Ghost().Icon(icoCopy).Clicked() {
							_ = app.SetClipboardText(m.t().resp.Body)
							m.toaster.Show("已复制", "响应体已复制到剪贴板", ui.ToastSuccess)
						}
						if ui.Button(c, "保存到文件").Small().Ghost().Icon(icoDownload).Tooltip("保存响应体到文件").Clicked() {
							m.c.After(func() { m.saveResponseToFile() })
						}
					}
				} else if m.t().sending {
					ui.Spinner(c)
					ui.Text(c, "发送中…").Muted().FontSize(12)
				}
			})
			ui.Divider(c)
			if m.t().resp == nil && !m.t().sending && m.t().fromHistory {
				ui.Text(c, "这条历史记录没有保存响应快照（旧版本只记录请求）；重新发送后即可查看结果。").
					Muted().FontSize(12).PadX(10).PadY(6)
			}
			if m.running || len(m.runResults) > 0 {
				m.runResultsPanel(c, theme)
			}
			switch m.t().respTab {
			case "响应体":
				m.respBodyPanel(c, theme)
			case "响应头":
				m.respHeadersPanel(c, theme)
			}
			if m.t().resp != nil && len(m.t().assertResults) > 0 {
				ui.Divider(c)
				m.assertResultsPanel(c, theme)
			}
		})
	})
}

// assertResultsPanel lists the request's assertions against the response:
// one row each, the mismatches carrying what actually came back.
func (m *model) assertResultsPanel(c ui.C, theme *ui.Theme) {
	passed := 0
	for _, r := range m.t().assertResults {
		if r.pass {
			passed++
		}
	}
	allPass := passed == len(m.t().assertResults)
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.Row(c).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).
				Background(theme.Success.WithAlpha(0.15)).Center().Children(func() {
				ui.Text(c, "断言 "+strconv.Itoa(passed)+"/"+strconv.Itoa(len(m.t().assertResults))).FontSize(12).Bold().
					Color(theme.Success)
			})
			if !allPass {
				ui.Text(c, "存在未通过的断言").FontSize(12).Color(theme.Danger)
			}
			ui.Text(c, "随请求保存，集合运行时同样检查").Muted().FontSize(12)
		})
		// A Scroll needs a height of its own here: the column has none to
		// share, so Grow would collapse to zero. Each row is ~22 px; past four
		// the list scrolls.
		h := min(24*len(m.t().assertResults), 100)
		ui.Scroll(c).Height(float32(h)).Children(func() {
			for _, r := range m.t().assertResults {
				color := theme.Success
				mark := "✓"
				detail := ""
				if !r.pass {
					color = theme.Danger
					mark = "✗"
					detail = " — " + r.detail
				}
				ui.Row(c).Gap(8).Items(ui.Center).PadY(2).Children(func() {
					ui.Text(c, mark).FontSize(12).Color(color)
					ui.Text(c, r.desc).Grow(1).Ellipsis()
					ui.Text(c, detail).FontSize(12).Color(color).Ellipsis()
				})
			}
		})
	})
}

// saveResponseToFile writes the response body to the file the picker returns.
func (m *model) saveResponseToFile() {
	if m.t().resp == nil {
		return
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "保存响应",
		SuggestedName:    "response.json",
		DefaultExtension: ".json",
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return // the user dismissed the picker
		}
		m.toaster.Show("保存失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	if err := os.WriteFile(path, []byte(m.t().resp.Body), 0o644); err != nil {
		m.toaster.Show("保存失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已保存", path, ui.ToastSuccess)
}

// statusCodeColor is the colour a response status wears: green for 2xx, blue
// for 3xx, the app's orange for 4xx and red for 5xx.
func statusCodeColor(code int, theme *ui.Theme) gfx.Color {
	switch {
	case code >= 200 && code < 300:
		return theme.Success
	case code >= 300 && code < 400:
		return theme.Primary
	case code >= 400 && code < 500:
		// Accent is a surface colour, nearly invisible as text on light — the
		// same lesson the JSON tree's bools taught: 4xx gets the app's orange.
		return methodColor("POST")
	case code >= 500:
		return theme.Danger
	}
	return theme.MutedForeground
}

func (m *model) statusBadge(c ui.C, theme *ui.Theme) {
	code := m.t().resp.Status
	color := statusCodeColor(code, theme)
	ui.Row(c).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).Background(color.WithAlpha(0.15)).Center().Children(func() {
		ui.Text(c, strconv.Itoa(code)).Bold().Color(color)
	})
}

var respViews = []string{"树", "文本", "对比"}

func (m *model) respBodyPanel(c ui.C, theme *ui.Theme) {
	if m.t().resp == nil {
		if m.t().sending {
			ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "发送中…").Muted().FontSize(12)
			})
			return
		}
		emptyState(c, theme, icoSend, "尚未发送请求", "填好地址后点击发送，或按 Ctrl+Enter")
		ui.Row(c).Center().Children(func() {
			if ui.Button(c, "试一个示例请求").Outline().Icon(icoSend).Clicked() {
				c.After(func() {
					m.t().method = "GET"
					m.t().url = "https://api.github.com"
					m.send()
				})
			}
		})
		return
	}
	// the tab keeps its last few responses: flip through them to compare runs
	if len(m.t().respHistory) > 1 {
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			if ui.Button(c, "‹ 上一条").Small().Ghost().Disabled(m.t().respHistIdx <= 0).Clicked() {
				c.After(func() { m.t().showRespHistory(m.t().respHistIdx - 1) })
			}
			ui.Text(c, fmt.Sprintf("响应 %d/%d", m.t().respHistIdx+1, len(m.t().respHistory))).Mono().FontSize(12)
			if ui.Button(c, "下一条 ›").Small().Ghost().Disabled(m.t().respHistIdx >= len(m.t().respHistory)-1).Clicked() {
				c.After(func() { m.t().showRespHistory(m.t().respHistIdx + 1) })
			}
			ui.Spacer(c).Grow(1)
			ui.Text(c, m.t().respHistory[m.t().respHistIdx].res.StatusText).Muted().FontSize(12)
		})
	}
	if m.t().jsonRoot != nil {
		if m.t().respView == "树" {
			// the tree's search sits beside the view toggle; typing narrows the
			// rows to the matches and their ancestors
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.TextField(c, &m.t().jsonSearch, "搜索", "字段或值").Grow(1).Icon(icoSearch)
				ui.Choice(c, &m.t().respView, respViews, nil)
			})
			if m.t().jsonSearch != m.t().jsonSearchSeen {
				m.t().jsonSearchSeen = m.t().jsonSearch
				m.t().rebuildJSONRows()
			}
		} else {
			ui.Row(c).Justify(ui.End).Items(ui.Center).Children(func() {
				if m.t().respView == "文本" {
					ui.Checkbox(c, &m.t().textWrap, "换行").Tooltip("长行折行显示，不再横向滚动")
				}
				ui.Choice(c, &m.t().respView, respViews, nil)
			})
		}
		switch m.t().respView {
		case "树":
			ui.Tree(c, &m.t().jsonTree, len(m.t().jsonRows), m.jsonLabelFn, m.jsonContentFn).Grow(1)
			if i, ok := m.t().jsonTree.Toggled(); ok {
				c.After(func() { m.t().toggleJSONRow(i) })
			}
			if i, ok := m.t().jsonTree.Chosen(); ok {
				c.After(func() { m.t().toggleJSONRow(i) }) // a click on a branch row opens it too
			}
			if q := strings.TrimSpace(m.t().jsonSearch); q != "" && len(m.t().jsonRows) == 0 {
				ui.Text(c, "没有匹配“"+q+"”的字段或值").Muted().FontSize(12)
			}
			return
		case "对比":
			m.respDiffView(c, theme)
			return
		}
	}
	if m.t().textWrap {
		ui.Scroll(c).Grow(1).Children(func() {
			for _, line := range m.t().respLines {
				ui.Wrap(c, line).Mono().FontSize(13)
			}
		})
		return
	}
	ui.Scroll(c).Grow(1).Sideways().Children(func() {
		for _, line := range m.t().respLines {
			ui.Text(c, line).Mono().FontSize(13)
		}
	})
}

// respDiffView lines the current response up against the chosen one from the
// tab's response history: '=' in both, '+' only in the current, '-' only in
// the base. The alignment caches per (current, base) pair.
func (m *model) respDiffView(c ui.C, theme *ui.Theme) {
	t := m.t()
	if len(t.respHistory) < 2 {
		ui.Text(c, "只有一条响应，发送第二条后才能对比。").Muted().FontSize(12)
		return
	}
	if len(t.diffOpts) != len(t.respHistory) {
		t.diffOpts = t.diffOpts[:0]
		for i := range t.respHistory {
			t.diffOpts = append(t.diffOpts, fmt.Sprintf("响应 %d", i+1))
		}
	}
	if t.diffBase < 0 || t.diffBase >= len(t.respHistory) || t.diffBase == t.respHistIdx {
		// default to the adjacent response: the previous one, else the next
		if t.respHistIdx > 0 {
			t.diffBase = t.respHistIdx - 1
		} else {
			t.diffBase = t.respHistIdx + 1
		}
		t.diffBaseSel = t.diffOpts[t.diffBase]
	}
	if t.diffKeyA != t.respHistIdx || t.diffKeyB != t.diffBase {
		t.diffLines = diffLines(t.respHistory[t.respHistIdx].res.Body, t.respHistory[t.diffBase].res.Body, maxDiffLines)
		t.diffKeyA, t.diffKeyB = t.respHistIdx, t.diffBase
	}
	plus, minus := 0, 0
	for _, d := range t.diffLines {
		switch d.sign {
		case '+':
			plus++
		case '-':
			minus++
		}
	}
	ui.Row(c).Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("+%d −%d", plus, minus)).Mono().FontSize(12)
		ui.Spacer(c).Grow(1)
		ui.Text(c, "对比对象").Muted().FontSize(12)
		if ui.Choice(c, &t.diffBaseSel, t.diffOpts, nil).Changed() {
			for i, o := range t.diffOpts {
				if o == t.diffBaseSel {
					t.diffBase = i
					break
				}
			}
			m.invalidate()
		}
	})
	ui.Scroll(c).Grow(1).Children(func() {
		for _, d := range t.diffLines {
			color := theme.Foreground
			switch d.sign {
			case '+':
				color = theme.Success
			case '-':
				color = theme.Danger
			}
			sign := "="
			switch d.sign {
			case '+':
				sign = "+"
			case '-':
				sign = "−"
			}
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, sign).Mono().FontSize(12).Width(16).Color(color)
				ui.Text(c, d.text).Mono().FontSize(13).Grow(1).Color(color)
			})
		}
	})
}

// diffLine is one line of a response alignment: '=' in both, '+' only in the
// current response, '-' only in the base.
// maxDiffLines caps each side of a comparison so the alignment's table stays
// small; beyond the cap the tail collapses into a marker line.
const maxDiffLines = 1200

type diffLine struct {
	sign byte
	text string
}

// diffLines aligns two bodies' lines by their longest common subsequence.
func diffLines(now, base string, max int) []diffLine {
	a := splitLines(now, max)
	b := splitLines(base, max)
	// lcs[i][j] holds the LCS length of a[i:] and b[j:]
	lcs := make([][]int16, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int16, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			out = append(out, diffLine{'=', a[i]})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, diffLine{'+', a[i]})
			i++
		default:
			out = append(out, diffLine{'-', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		out = append(out, diffLine{'+', a[i]})
	}
	for ; j < len(b); j++ {
		out = append(out, diffLine{'-', b[j]})
	}
	return out
}

// splitLines breaks a body into lines (CRLF tolerated), capped.
func splitLines(body string, max int) []string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	if len(lines) <= max {
		return lines
	}
	out := append([]string(nil), lines[:max]...)
	return append(out, fmt.Sprintf("…（还有 %d 行未对比）", len(lines)-max))
}

func (m *model) respHeadersPanel(c ui.C, theme *ui.Theme) {
	if m.t().resp == nil || len(m.t().resp.Headers) == 0 {
		ui.Text(c, "无响应头").Muted()
		return
	}
	ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
		ui.Row(c).PadX(10).PadY(7).Gap(4).Items(ui.Center).Background(theme.Muted).Children(func() {
			ui.Text(c, "名称").Muted().FontSize(12).Width(220)
			ui.Text(c, "值").Muted().FontSize(12).Grow(1)
			if hasSensitiveHeader(m.t().resp.Headers) {
				label := "显示敏感值"
				if m.revealSensitive {
					label = "隐藏敏感值"
				}
				if ui.Button(c, label).XSmall().Ghost().Clicked() {
					m.revealSensitive = !m.revealSensitive
				}
			}
		})
		ui.Scroll(c).Grow(1).Children(func() {
			for _, h := range m.t().resp.Headers {
				value := h.Value
				if sensitiveHeader(h.Key) && !m.revealSensitive {
					value = maskHeaderValue(h.Key, value)
				}
				ui.Row(c).PadX(10).PadY(3).Gap(4).Children(func() {
					ui.Text(c, h.Key).Mono().FontSize(13).Width(220).Shrink(0).Ellipsis()
					ui.Paragraph(c, value, 0).Mono().FontSize(13).Grow(1)
				})
			}
		})
	})
}

// showRespHistory switches the tab's response area to one of its past
// responses, rebuilding the derived views (tree, lines, meta) for it.
func (t *tabState) showRespHistory(idx int) {
	if idx < 0 || idx >= len(t.respHistory) || idx == t.respHistIdx {
		return
	}
	t.respHistIdx = idx
	run := t.respHistory[idx]
	t.resp = &run.res
	t.assertResults = run.asserts
	if run.res.Err != "" {
		// a transport failure has no body: the error text IS the response
		t.jsonRoot = nil
		t.rebuildJSONRows()
		t.respLines = []string{run.res.Err}
		t.respMeta = ""
		return
	}
	if len(run.res.Body) <= maxTreeBytes {
		t.jsonRoot = parseJSONTree(run.res.Body)
	} else {
		t.jsonRoot = nil
	}
	t.rebuildJSONRows()
	t.respLines = cappedLines(run.res.Body, maxTextLines)
	t.respMeta = fmt.Sprintf("%d ms · %s", run.res.Elapsed.Milliseconds(), formatSize(run.res.Size))
}

// applyStoredResponse shows the snapshot kept with a history entry, so
// reopening history shows what that send returned. Entries saved before
// snapshots existed have none; it reports whether one was shown.
func (t *tabState) applyStoredResponse(s savedRequest) bool {
	if s.Status == 0 && s.RespBody == "" && s.RespErr == "" && len(s.RespHeaders) == 0 {
		return false
	}
	size := s.RespSize
	if size == 0 {
		size = len(s.RespBody)
	}
	statusText := s.RespStatus
	if statusText == "" {
		// entries written before the status text was kept
		statusText = http.StatusText(s.Status)
	}
	r := httpResult{
		Status:     s.Status,
		StatusText: statusText,
		Elapsed:    time.Duration(s.Ms) * time.Millisecond,
		Size:       size,
		Headers:    append([]kv(nil), s.RespHeaders...),
		Body:       s.RespBody,
		Err:        s.RespErr,
	}
	t.respHistory = []respRun{{res: r}}
	t.respHistIdx = -1
	t.respTab = "响应体"
	t.respView = "树"
	if s.RespTruncated {
		// a truncated body may no longer parse; show it as the text it is
		t.respView = "文本"
	}
	t.showRespHistory(0)
	return true
}

// cappedLines splits a body into lines and bounds the display, appending a
// marker that says how much was left out.
func cappedLines(body string, limit int) []string {
	lines := strings.Split(body, "\n")
	if len(lines) <= limit {
		return lines
	}
	kept := append([]string(nil), lines[:limit]...)
	return append(kept, fmt.Sprintf("…（响应过大，仅显示前 %d 行，共 %d 行；复制响应体仍为完整内容）", limit, len(lines)))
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
