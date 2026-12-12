package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// TestMain points the store at a throwaway file so tests do not read or write
// the user's real data.
func TestMain(m *testing.M) {
	dataPath = filepath.Join(os.TempDir(), "apitool-test-data.json")
	locationPath = filepath.Join(os.TempDir(), "apitool-test-location")
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	_ = os.Remove(locationPath)
	code := m.Run()
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	_ = os.Remove(locationPath)
	os.Exit(code)
}

// open runs the page with no window: the real painter, input and focus rules.
func open(t *testing.T, m *model) *app.Driver {
	t.Helper()
	page := ui.NewPage(ui.PageConfig{View: m.page, Theme: &m.theme})
	cfg := page.Config(config(m))
	m.inv = cfg.Invalidator
	driver, err := app.NewDriver(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(driver.Close)
	return driver
}

// click presses the middle of the control with the given name, as a user would.
func click(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no control named %q on screen", name)
}

// rightClick opens the context menu of the control with the given name. A tree
// row's name is a label of the row (IsLabel), and clicking it clicks the row.
func rightClick(t *testing.T, driver *app.Driver, name string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name {
			b := hit.Bounds
			if err := driver.ClickButton(b.X+b.Width/2, b.Y+b.Height/2, gfx.PointerButtonSecondary); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no control named %q on screen", name)
}

// drag presses at from and lets go at to, as a user moves the pointer.
func drag(t *testing.T, driver *app.Driver, fromX, fromY, toX, toY float32) {
	t.Helper()
	if err := driver.Move(fromX, fromY); err != nil {
		t.Fatal(err)
	}
	if err := driver.Press(fromX, fromY, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := driver.Move(toX, toY); err != nil {
		t.Fatal(err)
	}
	if err := driver.Release(toX, toY, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
}

func shows(driver *app.Driver, want string) bool {
	for _, label := range driver.Snapshot().Labels {
		if strings.Contains(label.Value, want) {
			return true
		}
	}
	for _, hit := range driver.Snapshot().Hits {
		if strings.Contains(hit.Label, want) {
			return true
		}
	}
	for _, node := range driver.Accessibility() {
		if strings.Contains(node.Label, want) || strings.Contains(node.Value, want) {
			return true
		}
	}
	return false
}

// waitFor advances the driver until cond holds or the deadline passes. Background
// work (an Effect) delivers its result through the invalidator, applied on the
// next advance.
func waitFor(t *testing.T, driver *app.Driver, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the condition")
		}
		if err := driver.Advance(16 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		runtime.Gosched()
	}
}

// clickN presses the middle of the nth control whose name starts with the
// given prefix (0-based): tab chips differ only by the path after the host,
// and the port is the test server's.
func clickN(t *testing.T, driver *app.Driver, name string, n int) {
	t.Helper()
	found := 0
	for _, hit := range driver.Snapshot().Hits {
		if strings.HasPrefix(hit.Label, name) && !hit.IsLabel {
			if found == n {
				b := hit.Bounds
				if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
					t.Fatal(err)
				}
				return
			}
			found++
		}
	}
	t.Fatalf("only %d controls named %q… on screen, wanted number %d", found, name, n)
}

func TestPageRenders(t *testing.T) {
	driver := open(t, newModel())
	for _, want := range []string{"发送", "URL", "收藏", "响应体", "保存到收藏", "复制代码"} {
		if !shows(driver, want) {
			t.Fatalf("the window does not show %q", want)
		}
	}
}

// onScreen reports whether a control with the exact given name is painted.
func onScreen(t *testing.T, driver *app.Driver, name string) bool {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel {
			return true
		}
	}
	return false
}

// TestSplitterFollowsDrag guards the panes against a Fill: a pane carrying
// Width/Height from a SplitterState's Pos must not also Fill, or the fill takes
// the room, the state moves and the panes stand still.
func TestSplitterFollowsDrag(t *testing.T) {
	m := newModel()
	driver := open(t, m)

	splitterOf := func(horizontal bool) gfx.Hit {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label != "Resize panes" {
				continue
			}
			if horizontal && hit.Bounds.Width > hit.Bounds.Height {
				return hit
			}
			if !horizontal && hit.Bounds.Width < hit.Bounds.Height {
				return hit
			}
		}
		return gfx.Hit{}
	}

	vertical := splitterOf(false)
	if vertical.Bounds.X != m.splitSide.Pos {
		t.Fatalf("vertical splitter at %v, want the sidebar's Pos %v", vertical.Bounds, m.splitSide.Pos)
	}

	// dragging right by 60px moves the state and the bar with it
	x := vertical.Bounds.X + vertical.Bounds.Width/2
	y := vertical.Bounds.Y + 300
	drag(t, driver, x, y, x+60, y)
	if err := driver.Advance(16 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if m.splitSide.Pos != 300 {
		t.Fatalf("after drag: side.Pos = %v, want 300", m.splitSide.Pos)
	}
	if at := splitterOf(false).Bounds.X; at != 300 {
		t.Fatalf("after drag the bar sits at %v, want 300", at)
	}

	// and the horizontal one follows too
	horizontal := splitterOf(true)
	if horizontal.Bounds.Y != 30+m.split.Pos {
		t.Fatalf("horizontal splitter at %v, want below the request panel (%v)", horizontal.Bounds, 30+m.split.Pos)
	}
	x = horizontal.Bounds.X + 200
	y = horizontal.Bounds.Y + horizontal.Bounds.Height/2
	drag(t, driver, x, y, x, y-80)
	if err := driver.Advance(16 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if m.split.Pos != 240 {
		t.Fatalf("after drag: split.Pos = %v, want 240", m.split.Pos)
	}
}

func TestShortcuts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	m := newModel()
	driver := open(t, m)
	m.t().url = srv.URL

	// Ctrl+Enter sends from anywhere
	if err := driver.Key(gfx.KeyEnter, ui.Primary); err != nil {
		t.Fatal(err)
	}
	waitFor(t, driver, func() bool { return m.t().resp != nil && !m.t().sending })
	if m.t().resp.Status != 200 {
		t.Fatalf("status = %d, want 200", m.t().resp.Status)
	}

	// Ctrl+S opens the save dialog, Escape leaves it, Ctrl+N clears the editor
	if err := driver.Chord(ui.Primary, "s"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, driver, func() bool { return m.saveOpen })
	if err := driver.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, driver, func() bool { return !m.saveOpen })

	m.t().url = "https://keep.example"
	m.t().method = "POST"
	if err := driver.Chord(ui.Primary, "n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, driver, func() bool { return !m.t().sending && m.t().url == "" })
	if m.t().method != "GET" {
		t.Fatalf("method = %s, want GET after Ctrl+N", m.t().method)
	}
}
