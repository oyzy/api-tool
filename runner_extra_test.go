package main

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestRunnerRetriesAndIterations: a 500 is retried, the successful retry is
// the recorded result, and the whole selection runs twice.
func TestRunnerRetriesAndIterations(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	m := newModel()
	freshTabs(m)
	m.collections = []savedRequest{{Name: "flaky", Method: "GET", URL: srv.URL}}
	m.runIterations = 2
	m.runRetries = 1
	m.runDelayMs = 0
	m.runStopOnFail = false

	driver := open(t, m)
	m.startRun([]int{0})
	waitFor(t, driver, func() bool { return !m.running && len(m.runResults) == 2 })

	if got := hits.Load(); got != 3 {
		t.Fatalf("hits = %d, want 3 (500, retry 200, second iteration 200)", got)
	}
	if m.runResults[0].attempts != 2 || m.runResults[1].attempts != 1 {
		t.Fatalf("attempts = %d/%d, want 2/1", m.runResults[0].attempts, m.runResults[1].attempts)
	}
	if m.runResults[0].iter != 0 || m.runResults[1].iter != 1 {
		t.Fatalf("iterations = %d/%d", m.runResults[0].iter, m.runResults[1].iter)
	}
	if m.runResults[0].failed() || m.runResults[1].failed() {
		t.Fatalf("results should pass: %+v", m.runResults)
	}
	if m.runIters != 2 {
		t.Fatalf("runIters = %d", m.runIters)
	}
}

// TestRunnerStopOnFailure: 失败即停 records the failing step, runs no later
// step, and folds the panel.
func TestRunnerStopOnFailure(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	m := newModel()
	freshTabs(m)
	m.collections = []savedRequest{
		{Name: "bad", Method: "GET", URL: srv.URL + "/bad"},
		{Name: "never", Method: "GET", URL: srv.URL + "/never"},
	}
	m.runIterations = 1
	m.runRetries = 2
	m.runStopOnFail = true

	driver := open(t, m)
	m.startRun([]int{0, 1})
	waitFor(t, driver, func() bool { return !m.running })

	if len(m.runResults) != 1 {
		t.Fatalf("results = %d, want only the failing step", len(m.runResults))
	}
	if got := hits.Load(); got != 3 {
		t.Fatalf("hits = %d, want 3 (1 try + 2 retries, no later step)", got)
	}
	if !m.runResults[0].failed() || !m.runFolded {
		t.Fatalf("result/folded = %+v / %v", m.runResults[0], m.runFolded)
	}
}

// TestRunnerDelayApplication: the first step starts at once, later steps (and
// retries) carry the configured pause.
func TestRunnerDelayApplication(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.collections = []savedRequest{
		{Name: "one", Method: "GET", URL: "https://example.com/1"},
		{Name: "two", Method: "GET", URL: "https://example.com/2"},
	}
	m.runDelayMs = 150
	m.runQueue = []runStep{{idx: 0, row: -1}, {idx: 1, row: -1}}
	m.runIndex = 0
	m.setNextRun()
	if m.runKey.Delay != 0 {
		t.Fatalf("first step delay = %s, want 0", m.runKey.Delay)
	}
	m.runIndex = 1
	m.setNextRun()
	if m.runKey.Delay != 150*time.Millisecond {
		t.Fatalf("second step delay = %s, want 150ms", m.runKey.Delay)
	}
}

// TestRunSettingsPersist: the runner settings survive a restart.
func TestRunSettingsPersist(t *testing.T) {
	oldPath := dataPath
	dataPath = filepath.Join(t.TempDir(), "data.json")
	defer func() {
		dataPath = oldPath
		_ = os.Remove(dataPath)
		_ = os.Remove(dataPath + ".bak")
	}()

	m := newModel()
	freshTabs(m)
	m.runIterations = 4
	m.runDelayMs = 250
	m.runRetries = 2
	m.runStopOnFail = true
	m.persist()

	m2 := newModel()
	if m2.runIterations != 4 || m2.runDelayMs != 250 || m2.runRetries != 2 || !m2.runStopOnFail {
		t.Fatalf("restored runner settings = %d/%d/%d/%v", m2.runIterations, m2.runDelayMs, m2.runRetries, m2.runStopOnFail)
	}
}

// TestRunReportJUnit parses the generated XML: valid syntax, the right counts,
// and escaped names/details.
func TestRunReportJUnit(t *testing.T) {
	rs := []runResult{
		{name: "通过 <&", row: -1, status: 200, elapsed: 10 * time.Millisecond, ok: true, assertTotal: 1},
		{name: "断言失败", row: -1, status: 200, elapsed: 20 * time.Millisecond, ok: true, assertTotal: 2, assertFailed: 1,
			assertDetail: `name="x" <bad>`},
		{name: "错误", row: -1, ok: false, err: "dial tcp: <timeout>"},
		{name: "服务端", row: -1, status: 503, ok: true},
	}
	doc := runReportJUnit(rs, time.Unix(0, 0).UTC())
	var suite struct {
		Tests    int `xml:"tests,attr"`
		Failures int `xml:"failures,attr"`
		Errors   int `xml:"errors,attr"`
		Cases    []struct {
			Name  string `xml:"name,attr"`
			Error *struct {
				Message string `xml:"message,attr"`
			} `xml:"error"`
			Failure *struct {
				Message string `xml:"message,attr"`
				Text    string `xml:",chardata"`
			} `xml:"failure"`
		} `xml:"testcase"`
	}
	if err := xml.Unmarshal([]byte(doc), &suite); err != nil {
		t.Fatalf("JUnit XML does not parse: %v\n%s", err, doc)
	}
	if suite.Tests != 4 || suite.Failures != 2 || suite.Errors != 1 {
		t.Fatalf("counts = tests %d failures %d errors %d", suite.Tests, suite.Failures, suite.Errors)
	}
	if suite.Cases[0].Name != "通过 <&" || suite.Cases[0].Failure != nil || suite.Cases[0].Error != nil {
		t.Fatalf("passing case = %+v", suite.Cases[0])
	}
	if suite.Cases[1].Failure == nil || !strings.Contains(suite.Cases[1].Failure.Text, `name="x" <bad>`) {
		t.Fatalf("failure case = %+v", suite.Cases[1])
	}
	if suite.Cases[2].Error == nil || !strings.Contains(suite.Cases[2].Error.Message, "<timeout>") {
		t.Fatalf("error case = %+v", suite.Cases[2])
	}
}

// TestRunReportHTML: the standalone page escapes step names and details.
func TestRunReportHTML(t *testing.T) {
	rs := []runResult{{
		name: "<script>alert(1)</script>", row: -1, status: 500, elapsed: time.Millisecond, ok: true,
		bodyExcerpt: "<img src=x onerror=alert(1)>",
	}}
	doc := runReportHTML(rs, time.Unix(0, 0).UTC())
	if strings.Contains(doc, "<script>alert(1)</script>") {
		t.Fatal("step name leaked unescaped into HTML")
	}
	if !strings.Contains(doc, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(doc, "失败详情") {
		t.Fatalf("HTML report missing escaped content:\n%s", doc)
	}
}

// TestRunSettingsDialogPaint opens the runner settings through the real
// painter, so a bad layout or an unbound field fails here.
func TestRunSettingsDialogPaint(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.openRunSettings()
	driver := open(t, m)
	waitFor(t, driver, func() bool {
		return shows(driver, "迭代次数") && shows(driver, "请求间隔") && shows(driver, "失败即停")
	})
}

// TestRunnerFailedSemantics pins what counts as a failure: transport errors,
// 5xx and assertions fail; 4xx is left to the assertions.
func TestRunnerFailedSemantics(t *testing.T) {
	cases := []struct {
		r    runResult
		want bool
	}{
		{runResult{ok: true, status: 200}, false},
		{runResult{ok: true, status: 404}, false},
		{runResult{ok: true, status: 500}, true},
		{runResult{ok: false}, true},
		{runResult{ok: true, status: 200, assertFailed: 1}, true},
	}
	for _, c := range cases {
		if got := c.r.failed(); got != c.want {
			t.Fatalf("failed(%+v) = %v, want %v", c.r, got, c.want)
		}
	}
}
