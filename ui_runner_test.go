package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunCollection(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	m := newModel()
	driver := open(t, m)
	m.collections = []savedRequest{
		{Name: "one", Method: "GET", URL: srv.URL + "/1"},
		{Name: "two", Method: "GET", URL: srv.URL + "/2"},
	}
	m.startRun(allIndices(2))
	waitFor(t, driver, func() bool { return !m.running && len(m.runResults) == 2 })
	if len(m.runResults) != 2 {
		t.Fatalf("results = %d, want 2 (hits=%d)", len(m.runResults), hits.Load())
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
}

// TestRunReportMarkdown: the report carries the verdict, one row per step and
// the failed assertions' details, plus data-run annotations and excerpts.
func TestRunReportMarkdown(t *testing.T) {
	rs := []runResult{
		{name: "登录", row: -1, status: 200, elapsed: 150 * time.Millisecond, ok: true, assertTotal: 1},
		{name: "查询", row: -1, status: 500, elapsed: 80 * time.Millisecond, assertTotal: 2, assertFailed: 1,
			assertDetail: "data.token = T-42（路径不存在）", bodyExcerpt: `{"err":"boom"}`},
	}
	report := runReportMarkdown(rs, time.Unix(0, 0).UTC(), "", nil)
	for _, want := range []string{"失败 1", "| 登录 | 200 |", "| 查询 | 500 |", "1/2 通过", "data.token = T-42", "失败步骤的响应片段", `{"err":"boom"}`} {
		if !strings.Contains(report, want) {
			t.Fatalf("report missing %q:\n%s", want, report)
		}
	}
	green := runReportMarkdown([]runResult{{name: "健康", status: 200, elapsed: 10 * time.Millisecond, ok: true}}, time.Unix(0, 0).UTC(), "", nil)
	if !strings.Contains(green, "全部通过") || strings.Contains(green, "失败断言") || strings.Contains(green, "响应片段") {
		t.Fatalf("green report =\n%s", green)
	}
	// a data-driven run names the file and marks every step with its row
	data := runReportMarkdown([]runResult{
		{name: "登录", row: 0, status: 200, elapsed: time.Millisecond, ok: true},
		{name: "查询", row: 0, status: 200, elapsed: time.Millisecond, ok: true},
		{name: "登录", row: 1, status: 500, elapsed: time.Millisecond},
	}, time.Unix(0, 0).UTC(), "users.csv", []string{"user", "pass"})
	for _, want := range []string{"数据：users.csv（2 行 × 2 列：user、pass）", "（数据第 1 行）", "（数据第 2 行）"} {
		if !strings.Contains(data, want) {
			t.Fatalf("data report missing %q:\n%s", want, data)
		}
	}
}

// TestParseCSV: BOM tolerated, blank rows dropped, short rows padded.
func TestParseCSV(t *testing.T) {
	cols, rows, err := parseCSV([]byte("\xef\xbb\xbfuser,pass\nalice,123\n\nbob\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 2 || cols[0] != "user" || cols[1] != "pass" {
		t.Fatalf("cols = %v", cols)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (the blank row dropped)", len(rows))
	}
	if len(rows[0]) != 2 || rows[0][0] != "alice" {
		t.Fatalf("row0 = %v", rows[0])
	}
	if len(rows[1]) != 2 || rows[1][0] != "bob" || rows[1][1] != "" {
		t.Fatalf("row1 = %v, want bob padded with an empty cell", rows[1])
	}
}

// TestRunnerVarChain: the runner's variable chain — a collection step whose
// assertion carries 存变量 extracts the response value into the active env
// BEFORE the next step starts, so the next request's {{var}} resolves to it.
func TestRunnerVarChain(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path)
		switch r.URL.Path {
		case "/login":
			fmt.Fprint(w, `{"data":{"token":"T-42"}}`)
		default:
			fmt.Fprint(w, `{"ok":true}`)
		}
	}))
	defer srv.Close()

	m := newModel()
	m.collections = nil
	m.collections = append(m.collections,
		savedRequest{Name: "登录", Method: "GET", URL: srv.URL + "/login",
			Assertions: []assertion{{Kind: "json", Target: "data.token", Value: "T-42", Save: true}}},
		savedRequest{Name: "查询", Method: "GET", URL: srv.URL + "/query/{{token}}"},
	)
	m.rebuildCollRows()

	driver := open(t, m)
	m.startRun([]int{0, 1})
	waitFor(t, driver, func() bool { return !m.running })

	// step 1's response value was extracted into the active environment
	envIdx := m.activeEnvIndex()
	found := false
	for _, v := range m.envSets[envIdx].Vars {
		if v.Key == "token" && v.Value == "T-42" {
			found = true
		}
	}
	if !found {
		t.Fatalf("env vars = %+v, want token=T-42", m.envSets[envIdx].Vars)
	}
	// step 2 hit the URL with the extracted token substituted in
	if len(got) != 2 || got[1] != "/query/T-42" {
		t.Fatalf("request paths = %v, want step 2 chained to /query/T-42", got)
	}
	// both steps passed their assertions
	if len(m.runResults) != 2 {
		t.Fatalf("run results = %d, want 2", len(m.runResults))
	}
}
