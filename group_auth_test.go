package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// cleanGroupAuthStore keeps folder-auth tests from leaking persisted state
// into the tests that follow.
func cleanGroupAuthStore(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		_ = os.Remove(dataPath)
		_ = os.Remove(dataPath + ".bak")
	})
}

func findAuthHeader(headers []kv) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, "Authorization") {
			return h.Value
		}
	}
	return ""
}

func TestGroupAuthInheritance(t *testing.T) {
	cleanGroupAuthStore(t)
	m := newModel()
	freshTabs(m)
	m.groups = []string{"团队", "团队/子", "其他"}
	m.groupAuth = map[string]authConfig{
		"团队": {Type: "basic", Username: "u", Password: "p"},
	}
	m.collections = []savedRequest{
		{Name: "继承", Group: "团队/子", Method: "GET", URL: "https://a.example/x"},
		{Name: "自有", Group: "团队/子", Method: "GET", URL: "https://a.example/y",
			Auth: authConfig{Type: "bearer", Token: "own"}},
		{Name: "关闭", Group: "团队/子", Method: "GET", URL: "https://a.example/z",
			Auth: authConfig{Type: "none"}},
		{Name: "外部", Method: "GET", URL: "https://a.example/out"},
	}

	// the parent folder's auth reaches a nested folder's request
	if got := findAuthHeader(m.toOutgoing(m.collections[0], true, nil).Headers); got != "Basic dTpw" {
		t.Fatalf("inherited header = %q, want Basic dTpw", got)
	}
	// the editor inherits through the entry it is editing
	m.loadCollection(0)
	if got := findAuthHeader(m.buildOutgoing().Headers); got != "Basic dTpw" {
		t.Fatalf("editor inherited header = %q", got)
	}
	m.t().auth = authConfig{Type: "bearer", Token: "tab"}
	if got := findAuthHeader(m.buildOutgoing().Headers); got != "Bearer tab" {
		t.Fatalf("editor own header = %q", got)
	}
	m.t().auth = authConfig{Type: "none"}
	if got := findAuthHeader(m.buildOutgoing().Headers); got != "" {
		t.Fatalf("editor none header = %q, want no auth", got)
	}
	// an explicit request choice wins, and none opts out
	if got := findAuthHeader(m.toOutgoing(m.collections[1], true, nil).Headers); got != "Bearer own" {
		t.Fatalf("own header = %q", got)
	}
	if got := findAuthHeader(m.toOutgoing(m.collections[2], true, nil).Headers); got != "" {
		t.Fatalf("none header = %q, want no auth", got)
	}
	if got := findAuthHeader(m.toOutgoing(m.collections[3], true, nil).Headers); got != "" {
		t.Fatalf("group-less header = %q, want no auth", got)
	}

	// the nearest folder wins, with variables resolved at send time
	m.groupAuth["团队/子"] = authConfig{Type: "bearer", Token: "tok-{{n}}"}
	if got := findAuthHeader(m.toOutgoing(m.collections[0], true, []kv{{Key: "n", Value: "9"}}).Headers); got != "Bearer tok-9" {
		t.Fatalf("nested override = %q", got)
	}
	// none on a nested folder blocks its parent's auth
	m.groupAuth["团队/子"] = authConfig{Type: "none"}
	if got := findAuthHeader(m.toOutgoing(m.collections[0], true, nil).Headers); got != "" {
		t.Fatalf("nested none = %q, want no auth", got)
	}

	// OAuth folder auth resolves into the send's token settings
	m.groupAuth["团队/子"] = authConfig{
		Type: "oauth2", OAuthGrant: "client_credentials",
		OAuthTokenURL: "https://auth.example/token", OAuthClientID: "cid",
	}
	o := m.toOutgoing(m.collections[0], true, nil)
	if o.OAuth == nil || o.OAuth.TokenURL != "https://auth.example/token" || o.OAuth.ClientID != "cid" {
		t.Fatalf("inherited oauth = %+v", o.OAuth)
	}

	// the auth panel only offers 显式无鉴权 when there is something to override
	m.t().editing = 0
	m.t().auth = authConfig{}
	if !containsString(m.authChoices(m.t()), "none") {
		t.Fatalf("auth choices = %v, want explicit none", m.authChoices(m.t()))
	}
	m.t().editing = -1
	if containsString(m.authChoices(m.t()), "none") {
		t.Fatalf("auth choices = %v, want no explicit none without folder auth", m.authChoices(m.t()))
	}
}

func TestGroupAuthFollowsFolders(t *testing.T) {
	cleanGroupAuthStore(t)
	m := newModel()
	freshTabs(m)
	m.groups = []string{"A", "A/B", "C"}
	m.groupAuth = map[string]authConfig{
		"A":   {Type: "bearer", Token: "a"},
		"A/B": {Type: "basic", Username: "b"},
		"C":   {Type: "bearer", Token: "c"},
	}
	m.collections = []savedRequest{{Name: "r", Group: "A/B", Method: "GET", URL: "https://x"}}

	// rename rewrites the folder and its subfolder keys
	m.groupRename, m.groupParent, m.groupName, m.groupOpen = "A", "", "Z", true
	m.confirmGroupDialog()
	if m.groupAuth["Z"].Token != "a" || m.groupAuth["Z/B"].Username != "b" {
		t.Fatalf("auth after rename = %+v", m.groupAuth)
	}
	if m.collections[0].Group != "Z/B" {
		t.Fatalf("group after rename = %q", m.collections[0].Group)
	}
	if _, ok := m.groupAuth["A"]; ok {
		t.Fatalf("old folder auth survived rename: %+v", m.groupAuth)
	}

	// moving a folder under another keeps both levels' auth
	m.moveFolderTo("Z", "C")
	if m.groupAuth["C/Z"].Token != "a" || m.groupAuth["C/Z/B"].Username != "b" {
		t.Fatalf("auth after move = %+v", m.groupAuth)
	}
	if m.collections[0].Group != "C/Z/B" {
		t.Fatalf("group after move = %q", m.collections[0].Group)
	}

	// deleting drops the subtree's auth but keeps the new parent's
	m.deleteGroup("C/Z")
	for g := range m.groupAuth {
		if g == "C/Z" || strings.HasPrefix(g, "C/Z/") {
			t.Fatalf("deleted folder auth survived: %+v", m.groupAuth)
		}
	}
	if m.groupAuth["C"].Token != "c" {
		t.Fatalf("parent auth lost: %+v", m.groupAuth)
	}
	if m.collections[0].Group != "C" {
		t.Fatalf("fallback group = %q", m.collections[0].Group)
	}

	// the dialog commits the draft only on 保存, and 继承上级 clears the entry
	m.groupAuthPath = "A"
	m.groupAuthDraft = authConfig{Type: "bearer", Token: "dialog"}
	m.confirmGroupAuthDialog()
	if m.groupAuth["A"].Token != "dialog" {
		t.Fatalf("dialog save = %+v", m.groupAuth)
	}
	m.groupAuthPath = "A"
	m.groupAuthDraft = authConfig{}
	m.confirmGroupAuthDialog()
	if _, ok := m.groupAuth["A"]; ok {
		t.Fatalf("dialog clear left auth: %+v", m.groupAuth)
	}

	// clearing one folder removes only its override
	m.setGroupAuth("C", authConfig{})
	if _, ok := m.groupAuth["C"]; ok {
		t.Fatalf("cleared auth survived: %+v", m.groupAuth)
	}
}

func TestGroupAuthBackupRoundTrip(t *testing.T) {
	cleanGroupAuthStore(t)
	m := newModel()
	freshTabs(m)
	m.groups = []string{"Svc", "Svc/Sub"}
	m.groupAuth = map[string]authConfig{
		"Svc":     {Type: "bearer", Token: "root-token"},
		"Svc/Sub": {Type: "none"},
	}
	m.collections = []savedRequest{{Name: "r", Group: "Svc/Sub", Method: "GET", URL: "https://x"}}
	raw := m.exportCollectionsJSON()

	m2 := newModel()
	freshTabs(m2)
	m2.groups = nil
	m2.collections = nil
	m2.groupAuth = map[string]authConfig{}
	if _, _, _, err := m2.importCollectionsJSON(raw); err != nil {
		t.Fatal(err)
	}
	if m2.groupAuth["Svc"].Token != "root-token" || m2.groupAuth["Svc/Sub"].Type != "none" {
		t.Fatalf("imported group auth = %+v", m2.groupAuth)
	}
	if len(m2.collections) != 1 || m2.collections[0].Group != "Svc/Sub" {
		t.Fatalf("imported collections = %+v", m2.collections)
	}
	if got := findAuthHeader(m2.toOutgoing(m2.collections[0], true, nil).Headers); got != "" {
		t.Fatalf("imported none header = %q, want no auth", got)
	}
	// the store persists folder auth alongside the folders, and a fresh model
	// loads it back
	if data := loadStore(); data.GroupAuth["Svc"].Token != "root-token" {
		t.Fatalf("persisted group auth = %+v", data.GroupAuth)
	}
	m3 := newModel()
	if m3.groupAuth["Svc"].Token != "root-token" || m3.groupAuth["Svc/Sub"].Type != "none" {
		t.Fatalf("reloaded group auth = %+v", m3.groupAuth)
	}
}

func findExportFolder(items []pmExportItem, name string) *pmExportItem {
	for i := range items {
		if items[i].Request == nil && items[i].Name == name {
			return &items[i]
		}
		if f := findExportFolder(items[i].Item, name); f != nil {
			return f
		}
	}
	return nil
}

func TestPostmanFolderAuthRoundTrip(t *testing.T) {
	groups := []string{"服务", "服务/子"}
	collections := []savedRequest{
		{Name: "继承", Group: "服务", Method: "GET", URL: "https://a.example/a"},
		{Name: "关闭", Group: "服务", Method: "GET", URL: "https://a.example/b",
			Auth: authConfig{Type: "none"}},
	}
	groupAuth := map[string]authConfig{
		"服务": {Type: "oauth2", OAuthGrant: "client_credentials",
			OAuthTokenURL: "https://auth.example/token", OAuthClientID: "cid",
			OAuthClientSecret: "sec", OAuthScope: "read"},
	}
	doc := buildPostmanCollection("svc", groups, collections, groupAuth)
	if f := findExportFolder(doc.Item, "服务"); f == nil || f.Auth == nil || f.Auth.Type != "oauth2" {
		t.Fatalf("exported folder auth = %+v", f)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	res, err := parsePostmanFile(raw, "svc")
	if err != nil {
		t.Fatal(err)
	}
	if a := res.groupAuth["服务"]; a.Type != "oauth2" || a.OAuthTokenURL != "https://auth.example/token" || a.OAuthScope != "read" {
		t.Fatalf("imported folder auth = %+v", a)
	}
	inherited, ok := findSaved(res.collections, "继承")
	if !ok || inherited.Auth.Type != "" {
		t.Fatalf("folder member auth = %+v, want inherited (empty)", inherited.Auth)
	}
	off, ok := findSaved(res.collections, "关闭")
	if !ok || off.Auth.Type != "none" {
		t.Fatalf("noauth member = %+v", off.Auth)
	}

	m := newModel()
	freshTabs(m)
	m.groups = append([]string(nil), res.groups...)
	m.collections = append([]savedRequest(nil), res.collections...)
	m.groupAuth = res.groupAuth
	o := m.toOutgoing(inherited, true, nil)
	if o.OAuth == nil || o.OAuth.TokenURL != "https://auth.example/token" || o.OAuth.ClientID != "cid" {
		t.Fatalf("inherited send oauth = %+v", o.OAuth)
	}
	if got := findAuthHeader(m.toOutgoing(off, true, nil).Headers); got != "" {
		t.Fatalf("noauth send header = %q", got)
	}
}
