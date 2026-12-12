package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveResponseToFile(t *testing.T) {
	m := newModel()
	driver := open(t, m)
	path := filepath.Join(t.TempDir(), "resp.json")
	if err := driver.QueueSaveFile(path, nil); err != nil {
		t.Fatal(err)
	}
	m.t().resp = &httpResult{Body: `{"hello":"world"}`, Status: 200, StatusText: "200 OK"}
	m.invalidate()
	waitFor(t, driver, func() bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == "保存到文件" && !hit.IsLabel {
				return true
			}
		}
		return false
	})

	click(t, driver, "保存到文件")
	waitFor(t, driver, func() bool {
		data, err := os.ReadFile(path)
		return err == nil && string(data) == `{"hello":"world"}`
	})
}

func TestJSONTree(t *testing.T) {
	root := parseJSONTree(`{"ok":true,"items":[{"id":1}],"note":"你好"}`)
	if root == nil || !root.branch || !root.open {
		t.Fatal("the root is not an expanded branch")
	}
	if len(root.children) != 3 {
		t.Fatalf("children = %d, want 3", len(root.children))
	}

	m := newModel()
	m.t().jsonRoot = root
	m.t().rebuildJSONRows()
	// the root expanded, its members collapsed: root, items, note, ok
	if len(m.t().jsonRows) != 4 {
		t.Fatalf("rows = %d, want 4", len(m.t().jsonRows))
	}
	if m.jsonLabelAt(0) != "{" {
		t.Fatalf("root label = %q, want {", m.jsonLabelAt(0))
	}

	// opening the items array shows its members
	m.t().toggleJSONRow(1)
	if len(m.t().jsonRows) != 5 {
		t.Fatalf("rows after open = %d, want 5 (root, items, 0, note, ok)", len(m.t().jsonRows))
	}
	if n := m.t().jsonRows[2]; !n.branch || n.depth != 2 {
		t.Fatalf("row 2 = %+v, want the inner object at depth 2", n)
	}

	m.t().toggleJSONRow(2) // open the {"id":1} object
	if len(m.t().jsonRows) != 6 {
		t.Fatalf("rows = %d, want 6", len(m.t().jsonRows))
	}

	if parseJSONTree("hello") != nil || parseJSONTree("") != nil || parseJSONTree("{bad") != nil {
		t.Fatal("non-JSON bodies must not build a tree")
	}
	if empty := parseJSONTree(`{}`); empty == nil || empty.branch || empty.valText != "{}" {
		t.Fatalf("empty object = %+v, want a {} leaf", empty)
	}

	// a response builds its tree when it lands
	m2 := newModel()
	m2.applyResult(0, httpResult{Status: 200, Body: `[1,2]`}, nil)
	if m2.t().jsonRoot == nil || len(m2.t().jsonRows) != 3 {
		t.Fatalf("applyResult: rows = %d, want 3 (root, 0, 1)", len(m2.t().jsonRows))
	}
}

// TestApplyResultCaps: the JSON tree is skipped for oversized bodies and the
// text view is bounded, with the full body still available for 复制响应体.
func TestApplyResultCaps(t *testing.T) {
	m := newModel()
	freshTabs(m)

	manyLines := strings.Repeat("line\n", maxTextLines+500)
	m.applyResult(0, httpResult{Status: 200, Body: manyLines}, nil)
	if len(m.t().respLines) != maxTextLines+1 {
		t.Fatalf("respLines = %d, want capped %d + marker", len(m.t().respLines), maxTextLines)
	}
	if !strings.Contains(m.t().respLines[maxTextLines], "仅显示前") {
		t.Fatalf("last line = %q, want the truncation marker", m.t().respLines[maxTextLines])
	}

	big := `{"pad":"` + strings.Repeat("x", maxTreeBytes) + `"}`
	m.applyResult(0, httpResult{Status: 200, Body: big}, nil)
	if m.t().jsonRoot != nil {
		t.Fatal("an oversized body must skip the JSON tree")
	}
}

// TestRespHistorySwitch: two sends keep both responses; the switcher rebuilds
// the views for whichever is selected.
func TestRespHistorySwitch(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.applyResult(0, httpResult{Status: 200, Body: `{"n":1}`, Elapsed: 10 * time.Millisecond}, nil)
	m.applyResult(0, httpResult{Status: 200, Body: `{"n":2}`, Elapsed: 20 * time.Millisecond}, nil)
	if len(m.t().respHistory) != 2 || m.t().respHistIdx != 1 {
		t.Fatalf("history = %d idx = %d, want 2/1", len(m.t().respHistory), m.t().respHistIdx)
	}
	if m.t().resp.Body != `{"n":2}` {
		t.Fatalf("visible body = %q, want the latest", m.t().resp.Body)
	}

	m.t().showRespHistory(0)
	if m.t().resp.Body != `{"n":1}` || m.t().respHistIdx != 0 {
		t.Fatalf("after switch: body = %q idx = %d", m.t().resp.Body, m.t().respHistIdx)
	}
	if m.t().jsonRoot == nil || m.t().jsonRoot.children[0].valText != `1` {
		t.Fatalf("the tree was not rebuilt for the older response")
	}
	if m.t().respMeta == "" {
		t.Fatal("respMeta was not rebuilt")
	}

	m.t().showRespHistory(1)
	if m.t().resp.Body != `{"n":2}` {
		t.Fatal("switching back to the latest failed")
	}
}

// TestDiffLines: shared lines equal, the current side's extras are +, the
// base's are −, and both sides cap with a marker.
func TestDiffLines(t *testing.T) {
	d := diffLines("a\nb\nc", "a\nx\nc", 100)
	var plus, minus, same []string
	for _, l := range d {
		switch l.sign {
		case '+':
			plus = append(plus, l.text)
		case '-':
			minus = append(minus, l.text)
		default:
			same = append(same, l.text)
		}
	}
	if strings.Join(same, "|") != "a|c" || strings.Join(plus, "|") != "b" || strings.Join(minus, "|") != "x" {
		t.Fatalf("diff = %+v (same %v + %v - %v)", d, same, plus, minus)
	}
	capped := diffLines("1\n2\n3", "1\n2\n3", 2)
	if len(capped) != 3 || capped[2].sign != '=' || !strings.Contains(capped[2].text, "还有") {
		t.Fatalf("capped diff = %+v", capped)
	}
}

// TestJSONTreeSearch: the search keeps the matches and their ancestors,
// expanded, in pre-order — and drops unrelated branches.
func TestJSONTreeSearch(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.applyResult(0, httpResult{Status: 200, Body: `{"data":{"token":"T-42","nested":{"deep":"hello"}},"other":1}`}, nil)
	m.t().jsonSearch = "deep"
	m.t().rebuildJSONRows()
	var keys []string
	for _, n := range m.t().jsonRows {
		keys = append(keys, n.keyText)
	}
	joined := strings.Join(keys, "|")
	if !strings.Contains(joined, "deep") || !strings.Contains(joined, "nested") || !strings.Contains(joined, "data") {
		t.Fatalf("search rows missing the ancestor chain: %v", keys)
	}
	if strings.Contains(joined, "token") || strings.Contains(joined, "other") {
		t.Fatalf("unrelated rows leaked into the search: %v", keys)
	}
	if len(m.t().jsonRows) != 4 { // root → data → nested → deep
		t.Fatalf("rows = %d (%v), want 4 in pre-order", len(m.t().jsonRows), keys)
	}
	// right-click paths still resolve through the filtered rows
	if _, leaf, ok := m.t().jsonPathOf(len(m.t().jsonRows) - 1); !ok || leaf != "deep" {
		t.Fatalf("path of last row = %q ok=%v, want deep", leaf, ok)
	}
}
