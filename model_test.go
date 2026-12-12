package main

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestThemePresets: at least five distinct looks, each buildable, and the
// choice persists across a restart.
func TestThemePresets(t *testing.T) {
	if len(themePresets) < 5 {
		t.Fatalf("themes = %d, want at least 5", len(themePresets))
	}
	seen := map[string]bool{}
	backgrounds := map[string]int{}
	for _, p := range themePresets {
		if seen[p.name] {
			t.Fatalf("duplicate theme name %q", p.name)
		}
		seen[p.name] = true
		th := p.build()
		if th.Background.Alpha == 0 {
			t.Fatalf("theme %q has a transparent background", p.name)
		}
		key := fmt.Sprintf("%v", th.Background)
		backgrounds[key]++
	}
	for name, n := range backgrounds {
		if n > 1 {
			t.Fatalf("theme %v's background is shared by %d presets", name, n)
		}
	}

	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	m := newModel()
	m.setTheme(3)
	if m.theme.Background != themePresets[3].build().Background {
		t.Fatal("setTheme did not apply the preset")
	}
	if themePresets[m.themeIdx].name != themePresets[3].name {
		t.Fatalf("themeIdx = %d, want 3", m.themeIdx)
	}
	m.persist()
	m2 := newModel()
	if m2.themeIdx != 3 {
		t.Fatalf("themeIdx after restart = %d, want 3", m2.themeIdx)
	}
	if m2.theme.Background != themePresets[3].build().Background {
		t.Fatal("the restored model does not use the persisted theme")
	}
	// an out-of-range stored index clamps to the nearest valid preset
	saveStore(storeData{Theme: 99})
	m3 := newModel()
	if m3.themeIdx != len(themePresets)-1 {
		t.Fatalf("themeIdx for an out-of-range store = %d, want %d", m3.themeIdx, len(themePresets)-1)
	}
}

// TestStoreAtomicAndBackup: a save leaves the previous store as .bak, and a
// store file that fails to parse falls back to that backup instead of
// presenting an empty world.
func TestStoreAtomicAndBackup(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	_ = os.Remove(dataPath + ".bak")

	m := newModel()
	m.collections = nil
	m.collections = append(m.collections, savedRequest{Name: "第一版"})
	m.persist()
	if b, err := os.ReadFile(dataPath); err != nil || !strings.Contains(string(b), "第一版") {
		t.Fatalf("first save missing: %v", err)
	}

	// the next save moves the first version to .bak
	m.collections[0].Name = "第二版"
	m.persist()
	bak, err := os.ReadFile(dataPath + ".bak")
	if err != nil || !strings.Contains(string(bak), "第一版") {
		t.Fatalf(".bak = %v, want the previous version", err)
	}
	live, _ := os.ReadFile(dataPath)
	if !strings.Contains(string(live), "第二版") {
		t.Fatal("live store was not updated")
	}

	// a torn write falls back to the .bak on load: the version before the
	// latest save, never an empty world
	_ = os.WriteFile(dataPath, []byte(`{"collections": [ {"Name"`), 0o644) // truncated
	m2 := newModel()
	if len(m2.collections) != 1 || m2.collections[0].Name != "第一版" {
		t.Fatalf("restored from torn write = %+v, want 第一版 from .bak", m2.collections)
	}
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	_ = os.Remove(dataPath + ".bak")
}

// TestDataDirSwitch: 更改数据目录 checkpoints the old store, points the
// location file at the new directory, and reloads the model from whatever is
// there; a fresh start reads the pointer file back.
func TestDataDirSwitch(t *testing.T) {
	dirA := t.TempDir() + string(os.PathSeparator) + "apitoolA"
	dirB := t.TempDir() + string(os.PathSeparator) + "apitoolB"
	seed := storeData{Collections: []savedRequest{{Name: "甲", Method: "GET", URL: "https://a.example"}}}
	b, _ := json.MarshalIndent(seed, "", "  ")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "data.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}

	m := newModel()
	freshTabs(m)
	oldDataPath := dataPath
	defer func() { dataPath = oldDataPath }()

	if err := m.switchDataDir(dirA); err != nil {
		t.Fatal(err)
	}
	if dataPath != filepath.Join(dirA, "data.json") {
		t.Fatalf("dataPath = %q, want dirA/data.json", dataPath)
	}
	if len(m.collections) != 1 || m.collections[0].Name != "甲" {
		t.Fatalf("collections after switch = %+v", m.collections)
	}
	if loadLocationOverride() != filepath.Join(dirA, "data.json") {
		t.Fatalf("pointer = %q, want dirA/data.json", loadLocationOverride())
	}

	// switching to a fresh directory reloads an empty workspace; the old
	// store's file is untouched
	if err := m.switchDataDir(dirB); err != nil {
		t.Fatal(err)
	}
	if len(m.collections) != 0 || len(m.tabs) != 1 {
		t.Fatalf("empty store: collections=%d tabs=%d", len(m.collections), len(m.tabs))
	}
	if loadLocationOverride() != filepath.Join(dirB, "data.json") {
		t.Fatalf("pointer = %q, want dirB/data.json", loadLocationOverride())
	}
	if b2, err := os.ReadFile(filepath.Join(dirA, "data.json")); err != nil || !strings.Contains(string(b2), "甲") {
		t.Fatalf("dirA store = %q (%v), want it untouched", b2, err)
	}

	// a fresh start honours the pointer file
	saved := dataPath
	dataPath = ""
	m2 := newModel()
	defer func() { dataPath = saved }()
	if dataPath != filepath.Join(dirB, "data.json") {
		t.Fatalf("dataPath from pointer = %q, want dirB/data.json", dataPath)
	}
	if len(m2.tabs) == 0 {
		t.Fatal("the restarted model has no tabs")
	}

	// switching to a store's own directory is a no-op
	if err := m2.switchDataDir(dataPath); err != nil {
		t.Fatal(err)
	}
	if loadLocationOverride() != filepath.Join(dirB, "data.json") {
		t.Fatalf("pointer changed on a no-op switch: %q", loadLocationOverride())
	}
}

// TestHashFuncs: the signature functions against well-known digests, with
// arguments that mix env vars, literals and other dynamic values.
func TestHashFuncs(t *testing.T) {
	envs := []kv{{Key: "secret", Value: "topsecret"}}
	cases := []struct{ in, want string }{
		{"{{$md5(\"abc\")}}", "900150983cd24fb0d6963f7d28e17f72"},
		{"{{$sha256(\"abc\")}}", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"{{$sha1(\"abc\")}}", "a9993e364706816aba3e25717850c26c9cd0d89d"},
		// parts join with no separator: env var + literal
		{"{{$md5(secret, \"-x\")}}", fmt.Sprintf("%x", md5.Sum([]byte("topsecret-x")))},
		// HMAC-SHA256("key", "The quick brown fox jumps over the lazy dog"),
		// cross-checked against Python's hmac stdlib
		{"{{$hmacsha256(\"key\", \"The quick brown fox jumps over the lazy dog\")}}",
			"f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"},
		{"{{$base64(user, \":\", pass)}}", "dXNlcjpwYXNz"},
		{"{{$base64decode(\"dXNlcjpwYXNz\")}}", "user:pass"},
		{"{{$urlencode(\"a b&c\")}}", "a+b%26c"},
		{"{{$urldecode(\"a+b%26c\")}}", "a b&c"},
	}
	for _, tc := range cases {
		if got := substituteVars(tc.in, envs); got != tc.want {
			t.Fatalf("%s = %q, want %q", tc.in, got, tc.want)
		}
	}
	// unknown vars inside an argument stand as literal text, visible in the result
	if got := substituteVars("{{$md5(novar)}}", envs); got != fmt.Sprintf("%x", md5.Sum([]byte("novar"))) {
		t.Fatalf("unknown arg = %q", got)
	}
	// a quoted comma stays inside one argument
	if got := substituteVars("{{$md5(\"a,b\")}}", nil); got != fmt.Sprintf("%x", md5.Sum([]byte("a,b"))) {
		t.Fatalf("quoted comma = %q", got)
	}
}
