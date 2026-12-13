package main

// group_auth.go implements folder-level auth and its inheritance. A folder's
// auth belongs to the folder (not copied into each request), so editing the
// folder updates every member that has not chosen its own auth. A request or
// folder can store Type "none" to stop inheritance explicitly, the way
// Postman's noauth works.

import (
	"strings"

	"github.com/vivaui/viva/ui"
)

// groupAuthTypes are the folder dialog's choices: empty inherits the parent,
// none blocks inheritance, the rest match the request auth panel.
var groupAuthTypes = []string{"", "none", "basic", "bearer", "apikey", "oauth2"}

func groupAuthTypeLabel(t string) string {
	switch t {
	case "":
		return "继承上级（无）"
	case "none":
		return "无鉴权（阻断继承）"
	}
	return authTypeLabel(t)
}

// groupAuthFor returns the auth a folder's members inherit: the folder's own
// entry first, then each ancestor. The first entry found wins, including an
// explicit "none".
func (m *model) groupAuthFor(group string) authConfig {
	for g := group; g != ""; g = parentOf(g) {
		if a, ok := m.groupAuth[g]; ok && a.Type != "" {
			return a
		}
	}
	return authConfig{}
}

// requestAuth is the effective auth of a saved request or the editor's
// unsaved request: its own choice wins, an empty one inherits a folder, and
// "none" sends no auth at all.
func (m *model) requestAuth(a authConfig, group string) authConfig {
	if a.Type != "" {
		if a.Type == "none" {
			return authConfig{}
		}
		return a
	}
	inherited := m.groupAuthFor(group)
	if inherited.Type == "none" {
		return authConfig{}
	}
	return inherited
}

// activeGroup is the folder of the collection entry the active tab edits.
func (m *model) activeGroup() string {
	if e := m.t().editing; e >= 0 && e < len(m.collections) {
		return m.collections[e].Group
	}
	return ""
}

// setGroupAuth stores (or clears, for Type "") one folder's auth.
func (m *model) setGroupAuth(path string, a authConfig) {
	if path == "" {
		return
	}
	if a.Type == "" {
		delete(m.groupAuth, path)
		return
	}
	if m.groupAuth == nil {
		m.groupAuth = map[string]authConfig{}
	}
	m.groupAuth[path] = a
}

// remapGroupAuth rewrites the keys of a renamed or moved folder subtree, so
// a folder keeps its auth when its path changes.
func (m *model) remapGroupAuth(oldPath, newPath string) {
	if oldPath == "" || oldPath == newPath || len(m.groupAuth) == 0 {
		return
	}
	next := make(map[string]authConfig, len(m.groupAuth))
	for g, a := range m.groupAuth {
		switch {
		case g == oldPath:
			next[newPath] = a
		case strings.HasPrefix(g, oldPath+"/"):
			next[newPath+g[len(oldPath):]] = a
		default:
			next[g] = a
		}
	}
	m.groupAuth = next
}

// dropGroupAuth forgets a deleted folder and its subfolders.
func (m *model) dropGroupAuth(path string) {
	for g := range m.groupAuth {
		if g == path || strings.HasPrefix(g, path+"/") {
			delete(m.groupAuth, g)
		}
	}
}

// openGroupAuthDialog edits the folder's auth from the group context menu.
func (m *model) openGroupAuthDialog(path string) {
	m.groupAuthPath = path
	m.groupAuthDraft = m.groupAuth[path]
	m.groupAuthOpen = true
}

// confirmGroupAuthDialog applies the dialog: empty means 继承上级, so the
// folder's own entry is removed.
func (m *model) confirmGroupAuthDialog() {
	path := m.groupAuthPath
	m.groupAuthOpen = false
	if path == "" {
		return
	}
	m.setGroupAuth(path, m.groupAuthDraft)
	m.persist()
	if m.groupAuthDraft.Type == "" {
		m.toaster.Show("已清除分组鉴权", baseName(path)+" 改为继承上级", ui.ToastSuccess)
		return
	}
	m.toaster.Show("已保存分组鉴权", baseName(path)+"："+groupAuthTypeLabel(m.groupAuthDraft.Type), ui.ToastSuccess)
}
