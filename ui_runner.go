package main

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// runStats sums a run's steps: how many passed, how many failed (a step fails
// on a transport error, a non-2xx where it wanted 2xx, or a failed assertion),
// and how much wall time the steps took in total.
type runStats struct {
	pass, fail, assertFailed int
	total                    time.Duration
}

func runStatsOf(rs []runResult) runStats {
	var s runStats
	for _, r := range rs {
		if r.ok && r.assertFailed == 0 {
			s.pass++
		} else {
			s.fail++
		}
		s.assertFailed += r.assertFailed
		s.total += r.elapsed
	}
	return s
}

func (m *model) runResultsPanel(c ui.C, theme *ui.Theme) {
	st := runStatsOf(m.runResults)
	verdict, vColor := "", theme.MutedForeground
	switch {
	case m.running:
		verdict = "运行中…"
	case st.fail == 0:
		verdict = fmt.Sprintf("全部通过 · %d 步 · 总耗时 %s", st.pass, st.total.Round(time.Millisecond))
		vColor = theme.Success
	default:
		verdict = fmt.Sprintf("通过 %d · 失败 %d · 断言失败 %d · 总耗时 %s", st.pass, st.fail, st.assertFailed, st.total.Round(time.Millisecond))
		vColor = theme.Danger
	}
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Gap(10).Items(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("集合运行 %d/%d", len(m.runResults), len(m.runQueue))).Muted().FontSize(12)
			if m.running {
				ui.Text(c, verdict).FontSize(12).Color(vColor)
				ui.Spacer(c).Grow(1)
			} else {
				// done: the summary folds the step rows away — a click opens
				// them again, so the response area keeps its height
				chevron := "▸"
				if !m.runFolded {
					chevron = "▾"
				}
				box := ui.Row(c).PadX(6).PadY(2).Gap(6).Items(ui.Center).
					Hit(ui.ID(c), "运行结果摘要").
					Radius(theme.Metrics.RadiusControl).
					Hover(ui.Look{}.Background(theme.Hover)).
					Children(func() {
						ui.Text(c, chevron).FontSize(10).Color(theme.MutedForeground)
						ui.Text(c, verdict).FontSize(12).Color(vColor)
					})
				if box.Clicked() {
					c.After(func() { m.runFolded = !m.runFolded })
				}
				ui.Spacer(c).Grow(1)
				if ui.Button(c, "复制报告").Small().Ghost().Icon(icoCopy).Tooltip("Markdown 报告，可直接贴进工单或群聊").Clicked() {
					m.copyRunReport()
				}
			}
		})
		if m.running || !m.runFolded {
			// the rows live in a clipped column, never in a Grow'd Scroll:
			// inside a content-sized parent a Grow'd child shares no free room
			// and collapses to zero height, which hid every row but the title
			ui.Column(c).Gap(4).MaxHeight(160).Clip().Children(func() {
				for _, r := range m.runResults {
					color := theme.Success
					if !r.ok || r.assertFailed > 0 {
						color = theme.Danger
					}
					display := r.name
					if r.row >= 0 {
						display += " · 第" + strconv.Itoa(r.row+1) + "行"
					}
					ui.Row(c).Gap(8).Items(ui.Center).PadY(3).Children(func() {
						ui.Text(c, display).Grow(1).Ellipsis()
						ui.Text(c, runStatusText(r)).Mono().FontSize(12).Color(color)
					})
				}
			})
		}
	})
}

// copyRunReport puts a Markdown summary of the run on the clipboard: one row
// per step with its status, assertions and duration — ready to paste into a
// ticket or a chat.
func (m *model) copyRunReport() {
	report := runReportMarkdown(m.runResults, time.Now(), m.dataRunFile, m.dataRunCols)
	if err := app.SetClipboardText(report); err == nil {
		m.toaster.Show("已复制", "运行报告已复制到剪贴板", ui.ToastSuccess)
	}
}

// runReportMarkdown renders the run as a Markdown table: the form a ticket or
// a chat message wants. A data-driven run names its file and marks each step
// with the row it ran; failed steps carry a response-body excerpt.
func runReportMarkdown(rs []runResult, now time.Time, dataFile string, cols []string) string {
	st := runStatsOf(rs)
	verdict := "全部通过"
	if st.fail > 0 {
		verdict = fmt.Sprintf("失败 %d", st.fail)
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## 集合运行报告 — %s\n\n", now.Format("2006-01-02 15:04")))
	b.WriteString(fmt.Sprintf("- 结果：%s（共 %d 步）\n- 总耗时：%s\n", verdict, len(rs), st.total.Round(time.Millisecond)))
	if dataFile != "" && len(rs) > 0 && rs[0].row >= 0 {
		b.WriteString(fmt.Sprintf("- 数据：%s（%d 行 × %d 列：%s）\n", dataFile, countDataRows(rs), len(cols), strings.Join(cols, "、")))
	}
	b.WriteString("\n| 步骤 | 状态 | 断言 | 耗时 |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, r := range rs {
		status := strconv.Itoa(r.status)
		if r.err != "" {
			status = "错误：" + r.err
		}
		assert := "—"
		if r.assertTotal > 0 {
			assert = fmt.Sprintf("%d/%d 通过", r.assertTotal-r.assertFailed, r.assertTotal)
		}
		name := stepLabel(r)
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", name, status, assert, r.elapsed.Round(time.Millisecond)))
	}
	if st.assertFailed > 0 {
		b.WriteString("\n失败断言：\n")
		for _, r := range rs {
			if r.assertDetail != "" {
				b.WriteString("- " + stepLabel(r) + "：" + strings.ReplaceAll(r.assertDetail, "\n", "；") + "\n")
			}
		}
	}
	excerpted := false
	for _, r := range rs {
		if r.bodyExcerpt != "" {
			if !excerpted {
				excerpted = true
				b.WriteString("\n失败步骤的响应片段：\n")
			}
			b.WriteString("- " + stepLabel(r) + "：" + r.bodyExcerpt + "\n")
		}
	}
	return b.String()
}

// stepLabel names a run's step in reports: the entry's name, plus the data row
// when the run is data-driven.
func stepLabel(r runResult) string {
	if r.row >= 0 {
		return r.name + "（数据第 " + strconv.Itoa(r.row+1) + " 行）"
	}
	return r.name
}

// countDataRows counts the distinct data rows a run covered — max row + 1,
// so an interrupted last pass still counts.
func countDataRows(rs []runResult) int {
	rows := 0
	for _, r := range rs {
		if r.row+1 > rows {
			rows = r.row + 1
		}
	}
	return rows
}

// startRun runs the given collection entries once each.
func (m *model) startRun(indices []int) {
	m.startDataRun(indices, "", nil, nil)
}

// openDataRun shows the confirm dialog, reusing a CSV preloaded by a drop
// when there is one; otherwise it offers the picker first.
func (m *model) openDataRun(indices []int) {
	if m.dataRunRows == nil {
		if !m.pickDataRunFile() {
			return
		}
	}
	m.dataRunIndices = indices
	m.dataRunOpen = true
}

// pickDataRunFile offers the picker and parses the chosen CSV into the
// dialog's state; ok=false when the user canceled or the file was unusable.
func (m *model) pickDataRunFile() bool {
	files, err := app.OpenFiles(app.OpenFileOptions{
		Title:   "选择 CSV 数据文件",
		Filters: []app.FileFilter{{Name: "CSV", Pattern: "*.csv"}},
	})
	if err != nil {
		if !errors.Is(err, app.ErrCanceled) {
			m.toaster.Show("打开失败", err.Error(), ui.ToastError)
		}
		return false
	}
	if len(files) == 0 {
		return false
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		m.toaster.Show("读取失败", err.Error(), ui.ToastError)
		return false
	}
	cols, rows, err := parseCSV(b)
	if err != nil {
		m.toaster.Show("解析失败", err.Error(), ui.ToastError)
		return false
	}
	if len(rows) == 0 {
		m.toaster.Show("没有数据", "CSV 除表头外没有数据行", ui.ToastError)
		return false
	}
	m.dataRunFile = filepath.Base(files[0])
	m.dataRunCols, m.dataRunRows = cols, rows
	return true
}

// parseCSV reads a UTF-8 (BOM tolerated) CSV file: the first row names the
// columns, blank rows are dropped, short rows are padded with empty cells.
func parseCSV(b []byte) ([]string, [][]string, error) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) // the Windows BOM
	r := csv.NewReader(bytes.NewReader(b))
	r.FieldsPerRecord = -1 // tolerate ragged rows
	records, err := r.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	if len(records) == 0 {
		return nil, nil, fmt.Errorf("文件是空的")
	}
	header := make([]string, len(records[0]))
	for i, h := range records[0] {
		header[i] = strings.TrimSpace(h)
	}
	var rows [][]string
	for _, rec := range records[1:] {
		empty := true
		for _, f := range rec {
			if strings.TrimSpace(f) != "" {
				empty = false
				break
			}
		}
		if empty {
			continue
		}
		for len(rec) < len(header) {
			rec = append(rec, "")
		}
		rows = append(rows, rec)
	}
	return header, rows, nil
}

// startDataRun runs the entries once per CSV data row, row-major: each row
// drives a full pass of the collection, its columns joining the variable scope
// (row wins over the environment).
func (m *model) startDataRun(indices []int, file string, cols []string, rows [][]string) {
	if len(indices) == 0 {
		return
	}
	var steps []runStep
	if len(rows) == 0 {
		for _, idx := range indices {
			steps = append(steps, runStep{idx: idx, row: -1})
		}
	} else {
		for r := range rows {
			for _, idx := range indices {
				steps = append(steps, runStep{idx: idx, row: r})
			}
		}
	}
	m.runQueue = steps
	m.runIndex = 0
	m.runResults = nil
	m.running = true
	m.runFolded = false // a fresh run shows its step rows live
	m.dataRunFile, m.dataRunCols, m.dataRunRows = file, cols, rows
	m.setNextRun()
	m.invalidate()
}

// rowVars turns one data row into variables, the header row naming them;
// columns beyond the header become col4, col5, ….
func (m *model) rowVars(row int) []kv {
	if row < 0 || row >= len(m.dataRunRows) {
		return nil
	}
	var out []kv
	for i, v := range m.dataRunRows[row] {
		name := fmt.Sprintf("col%d", i+1)
		if i < len(m.dataRunCols) {
			name = m.dataRunCols[i]
		}
		out = append(out, kv{Key: name, Value: v})
	}
	return out
}

// runEnvs is the variable scope a runner step resolves against: the current
// data row first, then the active environment.
func (m *model) runEnvs(row int) []kv {
	return append(m.rowVars(row), m.activeEnvs()...)
}

func (m *model) setNextRun() {
	if m.runIndex >= len(m.runQueue) {
		m.running = false
		m.runKey = nil
		return
	}
	step := m.runQueue[m.runIndex]
	m.runKey = m.toOutgoing(m.collections[step.idx], m.t().followRedirects, m.runEnvs(step.row))
}

func (m *model) advanceRun(r httpResult, err error) {
	if m.runIndex >= len(m.runQueue) {
		return
	}
	step := m.runQueue[m.runIndex]
	idx := step.idx
	name := m.collections[idx].Name
	if err != nil {
		r.Err = err.Error()
	}
	envs := m.runEnvs(step.row)
	checked := runAssertions(m.collections[idx].Assertions, envs, &r)
	failed := 0
	var details []string
	for _, cr := range checked {
		if !cr.pass {
			failed++
			details = append(details, cr.desc+"（"+cr.detail+"）")
		}
	}
	// the variable chain: 存变量-flagged assertions write their extracted
	// values into the active environment BEFORE the next step starts, so its
	// {{references}} resolve to what the previous step actually returned
	m.applyExtractedVars(extractVars(m.collections[idx].Assertions, r.Body))
	excerpt := ""
	if failed > 0 || r.Status >= 400 || r.Err != "" {
		excerpt = bodyExcerpt(r.Body, 240)
	}
	m.runResults = append(m.runResults, runResult{
		name:         name,
		row:          step.row,
		status:       r.Status,
		elapsed:      r.Elapsed,
		ok:           r.Err == "",
		err:          r.Err,
		assertTotal:  len(checked),
		assertFailed: failed,
		assertDetail: strings.Join(details, "；"),
		bodyExcerpt:  excerpt,
	})
	m.runIndex++
	m.setNextRun()
	if !m.running {
		m.runFolded = true // done: fold to the summary until asked to open
	}
	m.invalidate()
}

// bodyExcerpt is a response body's opening stretch on one line, for the run
// report's failed steps.
func bodyExcerpt(body string, max int) string {
	b := strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	if b == "" {
		return ""
	}
	b = strings.ReplaceAll(b, "\n", " ⏎ ")
	if r := []rune(b); len(r) > max {
		b = string(r[:max]) + "…"
	}
	return b
}

func runStatusText(r runResult) string {
	if r.err != "" {
		return "错误"
	}
	text := strconv.Itoa(r.status) + " · " + r.elapsed.Round(time.Millisecond).String()
	if r.assertTotal > 0 {
		if r.assertFailed > 0 {
			text += " · 断言 " + strconv.Itoa(r.assertTotal-r.assertFailed) + "/" + strconv.Itoa(r.assertTotal)
		} else {
			text += " · 断言全过"
		}
	}
	return text
}
