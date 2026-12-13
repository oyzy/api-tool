package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestSaveToCollection(t *testing.T) {
	m := newModel()
	driver := open(t, m)
	m.t().url = "https://example.com"

	click(t, driver, "保存到收藏")
	waitFor(t, driver, func() bool { return m.saveOpen })
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "接口名" && !hit.IsLabel {
			b := hit.Bounds
			if err := driver.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
				t.Fatal(err)
			}
			if err := driver.Compose("我的接口"); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	click(t, driver, "保存")
	waitFor(t, driver, func() bool { return len(m.collections) == 1 })
	if m.collections[0].Name != "我的接口" {
		t.Fatalf("name = %q, want 我的接口", m.collections[0].Name)
	}
	if m.collections[0].Group != "" {
		t.Fatalf("group = %q, want 未分组 (empty)", m.collections[0].Group)
	}
}

func TestDeleteCollection(t *testing.T) {
	m := newModel()
	driver := open(t, m)
	m.collections = []savedRequest{
		{Name: "one", Method: "GET", URL: "https://a.example"},
		{Name: "two", Method: "POST", URL: "https://b.example"},
	}
	m.rebuildCollRows()
	m.invalidate()

	// the collection list is a tree now: a row's delete lives in its context menu
	waitFor(t, driver, func() bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == "one" {
				return true
			}
		}
		return false
	})
	rightClick(t, driver, "one")
	click(t, driver, "删除")
	// the confirm dialog stands between the menu and the deletion
	waitFor(t, driver, func() bool { return shows(driver, "确定要删除收藏") })
	click(t, driver, "删除") // the dialog's destructive button
	waitFor(t, driver, func() bool { return len(m.collections) == 1 })
	if m.collections[0].Name != "two" {
		t.Fatalf("after delete: collections = %v, want [two]", m.collections)
	}
}

func TestCollectionGroups(t *testing.T) {
	m := newModel()
	m.collections = []savedRequest{
		{Name: "a", Method: "GET"},
		{Name: "b", Method: "POST", Group: "服务"},
		{Name: "c", Method: "GET", Group: "服务"},
	}
	m.rebuildCollRows()

	// a group referenced by its members shows even though no folder was created;
	// requests without a group sit at the root, beside the folders
	if len(m.collRows) != 4 {
		t.Fatalf("rows = %+v, want 4 (服务, b, c, a)", m.collRows)
	}
	if !m.collRows[0].group || m.collRows[0].name != "服务" || m.collRows[0].count != 2 {
		t.Fatalf("first row = %+v, want the 服务 group of 2", m.collRows[0])
	}
	if m.collRows[1].coll != 1 || m.collRows[2].coll != 2 || m.collRows[3].coll != 0 {
		t.Fatalf("rows = %+v", m.collRows)
	}

	// folding a group hides only its members
	m.toggleGroup("服务")
	if len(m.collRows) != 2 {
		t.Fatalf("folded rows = %+v, want 2 (服务, a)", m.collRows)
	}

	// moving the last root request into the folder unfolds it
	m.moveCollTo(0, "服务")
	if len(m.collRows) != 4 {
		t.Fatalf("after move: rows = %+v, want 4 (服务, a, b, c)", m.collRows)
	}
	if m.collRows[1].coll != 0 {
		t.Fatalf("first member = %+v, want a", m.collRows[1])
	}

	// renaming carries the members with the group, even a derived one
	m.groupRename = "服务"
	m.groupName = "用户服务"
	m.confirmGroupDialog()
	if m.groups[0] != "用户服务" || m.collections[1].Group != "用户服务" {
		t.Fatalf("after rename: groups = %v, b.Group = %q", m.groups, m.collections[1].Group)
	}

	// deleting a folder drops its requests back to the root
	m.deleteGroup("用户服务")
	if len(m.groups) != 0 || m.collections[1].Group != "" {
		t.Fatalf("after delete: groups = %v, b.Group = %q", m.groups, m.collections[1].Group)
	}
	if len(m.collRows) != 3 || m.collRows[0].group {
		t.Fatalf("rows = %+v, want three root requests", m.collRows)
	}
}

func TestEmptyGroupPersists(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	m := newModel()
	m.groups = []string{"空组"}
	m.rebuildCollRows()
	if len(m.collRows) != 1 || !m.collRows[0].group || m.collRows[0].count != 0 {
		t.Fatalf("rows = %+v, want the empty folder alone", m.collRows)
	}
	m.persist()

	// the folder survives a restart: it lives in the store, not in its members
	m2 := newModel()
	var found bool
	for _, g := range m2.groups {
		if g == "空组" {
			found = true
		}
	}
	if !found || len(m2.collRows) != 1 || !m2.collRows[0].group {
		t.Fatalf("after reload: groups = %v rows = %+v, want 空组 kept", m2.groups, m2.collRows)
	}
}

func TestEditCollectionEntry(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	m := newModel()
	m.groups = []string{"服务"}
	m.rebuildCollRows()

	// 新建接口 in a group: an empty entry lands there and the editor holds it
	m.newInGroup("服务")
	if len(m.collections) != 1 || m.collections[0].Group != "服务" {
		t.Fatalf("collections = %+v, want one 服务 entry", m.collections)
	}
	if _, editing := m.editingEntry(); !editing {
		t.Fatal("新建接口 should put the editor in edit mode")
	}
	if m.t().method != "GET" || m.t().url != "" {
		t.Fatalf("editor = %s %q, want a blank GET", m.t().method, m.t().url)
	}

	// filling it in and saving updates the entry in place: no duplicate
	m.t().url = "https://api.example.com/users"
	m.saveName = "获取用户"
	m.saveGroup = "服务"
	m.confirmSaveDialog()
	if len(m.collections) != 1 {
		t.Fatalf("collections = %+v, want the entry updated, not appended", m.collections)
	}
	e := m.collections[0]
	if e.Name != "获取用户" || e.URL != "https://api.example.com/users" || e.Group != "服务" {
		t.Fatalf("entry = %+v, want the saved changes", e)
	}
	if _, editing := m.editingEntry(); !editing {
		t.Fatal("saving should keep the edit mode")
	}

	// opening an entry enters edit mode, 新建 leaves it
	m.loadCollection(0)
	if _, editing := m.editingEntry(); !editing {
		t.Fatal("loadCollection should enter edit mode")
	}
	m.newRequest()
	if _, editing := m.editingEntry(); editing {
		t.Fatal("新建 should leave edit mode")
	}

	// deleting the entry being edited clears the edit mode
	m.collections = []savedRequest{{Name: "a"}, {Name: "b"}}
	m.t().editing = 1
	m.deleteCollection(0)
	if m.t().editing != 0 {
		t.Fatalf("editing = %d, want 0 after the shift", m.t().editing)
	}
	m.deleteCollection(0)
	if _, editing := m.editingEntry(); editing {
		t.Fatal("deleting the edited entry should clear edit mode")
	}
}

func TestCollectionSearch(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak") // a fresh store: earlier tests may have persisted groups
	m := newModel()
	m.collections = []savedRequest{
		{Name: "获取用户"},
		{Name: "创建订单"},
		{Name: "健康检查"},
	}
	m.rebuildCollRows()
	if len(m.collRows) != 3 {
		t.Fatalf("rows = %+v, want all three", m.collRows)
	}

	// a query flattens the tree to the matching requests
	m.collQuery = "用户"
	m.rebuildCollRows()
	if len(m.collRows) != 1 || m.collRows[0].coll != 0 {
		t.Fatalf("filtered rows = %+v, want 获取用户 only", m.collRows)
	}

	// clearing it brings the tree back
	m.collQuery = ""
	m.rebuildCollRows()
	if len(m.collRows) != 3 {
		t.Fatalf("rows after clear = %+v, want all three", m.collRows)
	}
}

func TestNestedGroups(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	m := newModel()
	m.groups = []string{"G1", "G1/子"}
	m.collections = []savedRequest{
		{Name: "x", Group: "G1/子"},
		{Name: "y", Group: "G1"},
		{Name: "z"},
	}
	m.rebuildCollRows()
	// rows: G1(d0), 子(d1), x(d2), y(d1), z(d0)
	if len(m.collRows) != 5 {
		t.Fatalf("rows = %+v, want 5", m.collRows)
	}
	if !m.collRows[0].group || m.collRows[0].name != "G1" ||
		!m.collRows[1].group || m.collRows[1].name != "G1/子" {
		t.Fatalf("folders = %+v", m.collRows[0:2])
	}
	if m.collRows[2].coll != 0 || m.collRows[3].coll != 1 || m.collRows[4].coll != 2 {
		t.Fatalf("members = %+v", m.collRows[2:5])
	}
	for i, want := range []int{0, 1, 2, 1, 0} {
		if d := m.collNodeAt(i).Depth; d != want {
			t.Fatalf("depth of row %d = %d, want %d", i, d, want)
		}
	}

	// a folder nested into another takes its requests and subfolders with it
	m.groups = append(m.groups, "G2")
	m.moveFolderTo("G1/子", "G2")
	if m.groups[1] != "G2" || m.groups[2] != "G2/子" {
		t.Fatalf("groups = %v, want 子 moved under G2", m.groups)
	}
	if m.collections[0].Group != "G2/子" {
		t.Fatalf("x.Group = %q, want G2/子", m.collections[0].Group)
	}

	// renaming a folder rewrites its subfolders and their members
	m.openGroupDialog("G2")
	if m.groupName != "G2" {
		t.Fatalf("dialog name = %q, want the folder's own name", m.groupName)
	}
	m.groupName = "工作"
	m.confirmGroupDialog()
	if m.groups[1] != "工作" || m.groups[2] != "工作/子" || m.collections[0].Group != "工作/子" {
		t.Fatalf("after rename: groups = %v x.Group = %q", m.groups, m.collections[0].Group)
	}

	// a folder created through the dialog nests under its parent
	m.openNewGroupDialog("G1")
	m.groupName = "S"
	m.confirmGroupDialog()
	if m.groupIndex("G1/S") < 0 {
		t.Fatalf("groups = %v, want G1/S created", m.groups)
	}

	// deleting the mid folder sends its requests to the folder's parent
	m.deleteGroup("工作")
	if len(m.groups) != 2 || m.groupIndex("G1/S") < 0 {
		t.Fatalf("groups = %v, want 工作 and 工作/子 gone, G1/S kept", m.groups)
	}
	if m.collections[0].Group != "" {
		t.Fatalf("x.Group = %q, want it back at the root", m.collections[0].Group)
	}
}

func TestCollectionsExportImportRoundTrip(t *testing.T) {
	_ = os.Remove(dataPath)
	_ = os.Remove(dataPath + ".bak")
	m := newModel()
	m.groups = []string{"G1", "G1/子"}
	m.collections = []savedRequest{
		{Name: "x", Group: "G1/子", Method: "POST", URL: "https://x/a"},
		{Name: "y", Group: "G1"},
		{Name: "z"},
	}
	m.rebuildCollRows()

	doc := m.exportCollectionsJSON()

	// a fresh model imports the document: folders merge, requests append
	m2 := newModel()
	ng, added, _, err := m2.importCollectionsJSON(doc)
	if err != nil {
		t.Fatal(err)
	}
	if ng != 2 || added != 3 {
		t.Fatalf("newGroups = %d added = %d", ng, added)
	}
	if len(m2.groups) != 2 || m2.groups[0] != "G1" || m2.groups[1] != "G1/子" {
		t.Fatalf("groups = %v", m2.groups)
	}
	if len(m2.collections) != 3 {
		t.Fatalf("collections = %+v", m2.collections)
	}
	// the same document again: nothing new, everything updates in place
	_, added2, updated2, err := m2.importCollectionsJSON(doc)
	if err != nil {
		t.Fatal(err)
	}
	if added2 != 0 || updated2 != 3 || len(m2.collections) != 3 {
		t.Fatalf("re-import: added = %d updated = %d collections = %d, want 0/3/3", added2, updated2, len(m2.collections))
	}
	var x savedRequest
	for _, s := range m2.collections {
		if s.Name == "x" {
			x = s
		}
	}
	if x.Group != "G1/子" {
		t.Fatalf("x.Group = %q, want the nested path kept", x.Group)
	}
	m2.rebuildCollRows()
	// the tree: G1, 子, x, y, z
	if len(m2.collRows) != 5 {
		t.Fatalf("rows = %+v, want 5", m2.collRows)
	}
}

// TestPostmanImport: a v2.1 collection export (folders, query params,
// headers, raw JSON body, formdata, variables) and an environment export are
// mapped into the store's shapes.
func TestPostmanImport(t *testing.T) {
	collection := []byte(`{
	  "info": {"name": "示例集合", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
	  "item": [
	    {"name": "登录", "request": {
	      "method": "POST",
	      "url": {"raw": "https://api.example.com/login?app=1", "query": [{"key":"app","value":"1"}]},
	      "header": [{"key":"Authorization","value":"Bearer abc"},{"key":"X-Skip","value":"x","disabled":true}],
	      "body": {"mode":"raw","raw":"{\"user\":\"张三\"}","options":{"raw":{"language":"json"}}}
	    }},
	    {"name": "流程", "item": [
	      {"name": "查询", "request": {"method": "GET", "url": "https://api.example.com/query/{{id}}"}}
	    ]}
	  ],
	  "variable": [{"key":"id","value":"42"}]
	}`)
	res, err := parsePostmanFile(collection, "示例")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 2 {
		t.Fatalf("collections = %d, want 2", len(res.collections))
	}
	login := res.collections[0]
	if login.Name != "登录" || login.Group != "" || login.Method != "POST" {
		t.Fatalf("login = %+v", login)
	}
	if login.URL != "https://api.example.com/login" {
		t.Fatalf("login URL = %q, want the query stripped", login.URL)
	}
	if len(login.Params) != 1 || login.Params[0].Key != "app" || login.Params[0].Value != "1" {
		t.Fatalf("login params = %+v, want app=1", login.Params)
	}
	if len(login.Headers) != 2 || login.Headers[1].Disabled != true {
		t.Fatalf("headers = %+v, want the disabled flag kept", login.Headers)
	}
	if login.BodyType != "json" || login.Body != `{"user":"张三"}` {
		t.Fatalf("body = %s / %q", login.BodyType, login.Body)
	}
	query := res.collections[1]
	if query.Group != "流程" || query.URL != "https://api.example.com/query/{{id}}" {
		t.Fatalf("nested = %+v", query)
	}
	if len(res.groups) != 1 || res.groups[0] != "流程" {
		t.Fatalf("groups = %v", res.groups)
	}
	if len(res.envSets) != 1 || res.envSets[0].Name != "示例集合" || res.envSets[0].Vars[0].Key != "id" {
		t.Fatalf("envSets = %+v", res.envSets)
	}

	// an environment export maps to an env set
	env := []byte(`{"name":"开发环境","values":[{"key":"url","value":"https://dev.example"},{"key":"off","value":"x","enabled":false}]}`)
	envRes, err := parsePostmanFile(env, "环境")
	if err != nil {
		t.Fatal(err)
	}
	if len(envRes.envSets) != 1 || envRes.envSets[0].Name != "开发环境" || len(envRes.envSets[0].Vars) != 2 {
		t.Fatalf("env import = %+v", envRes.envSets)
	}

	// the model absorbs the result
	m := newModel()
	freshTabs(m)
	m.importPostmanFiles(nil) // a no-op must not panic
	m.collections = nil
	m.groups = nil
	m.importParsedResult(res)
	m.importParsedResult(envRes)
	if len(m.collections) != 2 || len(m.groups) != 1 {
		t.Fatalf("after merge: collections = %d groups = %d", len(m.collections), len(m.groups))
	}
	if m.envIndex("开发环境") < 0 {
		t.Fatalf("env sets after merge = %+v", m.envSets)
	}
}

// TestPostmanGraphQLAndEnv: collection exports with a GraphQL body import into
// the GraphQL editor, environment exports with enabled:false arrive disabled,
// and our own environment export round-trips through the same parser.
func TestPostmanGraphQLAndEnv(t *testing.T) {
	collection := []byte(`{
	  "info": {"name": "gql"},
	  "item": [
	    {"name": "用户查询", "request": {"method": "POST", "url": "https://a.example/graphql",
	      "body": {"mode": "graphql", "graphql": {"query": "query { user }", "variables": {"id": "3"}}}}}
	  ]
	}`)
	res, err := parsePostmanFile(collection, "gql")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 1 {
		t.Fatalf("collections = %d, want 1", len(res.collections))
	}
	cg := res.collections[0]
	if cg.BodyType != "graphql" || cg.GqlQuery != "query { user }" {
		t.Fatalf("graphql body = %+v", cg)
	}
	if !json.Valid([]byte(cg.GqlVars)) || !strings.Contains(cg.GqlVars, "3") {
		t.Fatalf("gql vars = %q", cg.GqlVars)
	}

	env := []byte(`{"name": "测试", "values": [
	  {"key": "host", "value": "a.example", "enabled": true},
	  {"key": "secret", "value": "x", "enabled": false}
	]}`)
	res, err = parsePostmanFile(env, "测试")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.envSets) != 1 || res.envSets[0].Name != "测试" {
		t.Fatalf("envSets = %+v", res.envSets)
	}
	vars := res.envSets[0].Vars
	if len(vars) != 2 || vars[0].Disabled || !vars[1].Disabled {
		t.Fatalf("vars = %+v, want secret disabled", vars)
	}

	exported := []pmEnvValue{
		{Key: "token", Value: "T-42", Type: "default", Enabled: true},
		{Key: "off", Value: "v", Type: "default", Enabled: false},
	}
	b, err := json.Marshal(struct {
		Name   string       `json:"name"`
		Values []pmEnvValue `json:"values"`
	}{Name: "回环", Values: exported})
	if err != nil {
		t.Fatal(err)
	}
	res, err = parsePostmanFile(b, "回环")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.envSets) != 1 || len(res.envSets[0].Vars) != 2 {
		t.Fatalf("round-trip envSets = %+v", res.envSets)
	}
	rt := res.envSets[0].Vars
	if rt[0].Key != "token" || rt[0].Value != "T-42" || rt[0].Disabled || !rt[1].Disabled {
		t.Fatalf("round-trip vars = %+v, want off disabled", rt)
	}
}

func TestPostmanAuth(t *testing.T) {
	collection := []byte(`{
	  "info": {"name": "带鉴权"},
	  "auth": {"type": "basic", "basic": [{"key":"username","value":"coll-u"},{"key":"password","value":"coll-p"}]},
	  "item": [
	    {"name": "继承集合鉴权", "request": {"method": "GET", "url": "https://a.example/inherited"}},
	    {"name": "自带 bearer", "request": {"method": "GET", "url": "https://a.example/bearer",
	      "auth": {"type": "bearer", "bearer": [{"key":"token","value":"req-tok"}]}}},
	    {"name": "显式无鉴权", "request": {"method": "GET", "url": "https://a.example/noauth", "auth": {"type": "noauth"}}},
	    {"name": "apikey 头", "request": {"method": "GET", "url": "https://a.example/apikey",
	      "auth": {"type": "apikey", "apikey": [{"key":"key","value":"X-API-Key"},{"key":"value","value":"secret"}]}}}
	  ]
	}`)
	res, err := parsePostmanFile(collection, "带鉴权")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 4 {
		t.Fatalf("collections = %d, want 4", len(res.collections))
	}
	if res.collections[0].Auth.Type != "basic" || res.collections[0].Auth.Username != "coll-u" {
		t.Fatalf("inherited auth = %+v", res.collections[0].Auth)
	}
	if res.collections[1].Auth.Type != "bearer" || res.collections[1].Auth.Token != "req-tok" {
		t.Fatalf("request auth = %+v, want the request's own bearer", res.collections[1].Auth)
	}
	if res.collections[2].Auth.Type != "none" {
		t.Fatalf("noauth = %+v, want explicit none", res.collections[2].Auth)
	}
	if res.collections[3].Auth.Type != "apikey" || res.collections[3].Auth.Key != "X-API-Key" {
		t.Fatalf("apikey auth = %+v", res.collections[3].Auth)
	}

	// the runner honours the imported auth too
	m := newModel()
	freshTabs(m)
	m.collections = res.collections
	m.rebuildCollRows()
	o := m.toOutgoing(m.collections[1], true, nil)
	if o.Headers[0].Key != "Authorization" || o.Headers[0].Value != "Bearer req-tok" {
		t.Fatalf("runner headers = %+v, want the imported bearer first", o.Headers)
	}
	if off := m.toOutgoing(m.collections[2], true, nil); len(off.Headers) != 0 {
		t.Fatalf("noauth headers = %+v, want none", off.Headers)
	}
}
