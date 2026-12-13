package main

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func headerValue(headers []kv, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, name) {
			return h.Value
		}
	}
	return ""
}

// TestOpenAPIExportRoundTrip writes the workspace as OpenAPI 3 and reads it
// back through our importer: folders, path/query/header parameters, bodies,
// form-data and all auth kinds must survive.
func TestOpenAPIExportRoundTrip(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.groups = []string{"用户", "用户/管理"}
	m.groupAuth = map[string]authConfig{"用户": {Type: "bearer", Token: "group-tok"}}
	m.collections = []savedRequest{
		{
			Name: "创建用户", Group: "用户/管理", Method: "POST",
			URL:      "https://api.example.com/users/{{id}}",
			Params:   []kv{{Key: "q", Value: "张 三"}, {Key: "skip", Value: "1", Disabled: true}},
			Headers:  []kv{{Key: "X-Test", Value: "yes"}, {Key: "Content-Type", Value: "application/json"}},
			BodyType: "json", Body: `{"name":"Ada"}`,
			Auth: authConfig{Type: "basic", Username: "u", Password: "p"},
		},
		{
			Name: "上传", Group: "用户", Method: "POST",
			URL:      "https://api.example.com/upload",
			BodyType: "form-data",
			FormFields: []formField{
				{Key: "note", Value: "hi"},
				{Key: "file", IsFile: true, FilePath: "C:\\tmp\\a.txt"},
			},
		},
		{
			Name: "登录", Method: "POST", URL: "https://api.example.com/login",
			BodyType: "form", Body: "user: bob\npass: x",
			Auth: authConfig{
				Type: "oauth2", OAuthGrant: "client_credentials",
				OAuthTokenURL: "https://auth.example/token", OAuthScope: "read write",
				OAuthClientID: "cid", OAuthClientSecret: "sec",
			},
		},
	}

	doc := m.buildOpenAPIDoc()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	res, err := parseOpenAPIFile(raw, "集合")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 3 {
		t.Fatalf("round-trip operations = %d, want 3", len(res.collections))
	}
	if !containsString(res.groups, "用户/管理") {
		t.Fatalf("nested folder lost: %v", res.groups)
	}
	create, ok := findSaved(res.collections, "创建用户")
	if !ok {
		t.Fatalf("missing 创建用户: %+v", res.collections)
	}
	if create.Group != "用户/管理" {
		t.Fatalf("group = %q", create.Group)
	}
	if create.URL != "https://api.example.com/users/{{id}}" {
		t.Fatalf("url = %q", create.URL)
	}
	if len(create.Params) != 1 || create.Params[0].Key != "q" || create.Params[0].Value != "张 三" {
		t.Fatalf("params = %+v, disabled rows must stay out", create.Params)
	}
	if len(create.Headers) != 1 || create.Headers[0].Key != "X-Test" {
		t.Fatalf("headers = %+v", create.Headers)
	}
	if create.BodyType != "json" || !strings.Contains(create.Body, "Ada") {
		t.Fatalf("body = %+v", create)
	}
	// OpenAPI's security scheme names the mechanism, not the secret: the
	// credentials stay in the scheme's runtime configuration.
	if create.Auth.Type != "basic" {
		t.Fatalf("basic auth = %+v", create.Auth)
	}
	upload, ok := findSaved(res.collections, "上传")
	if !ok || upload.BodyType != "form-data" || len(upload.FormFields) != 2 {
		t.Fatalf("upload = %+v", upload)
	}
	if upload.Auth.Type != "bearer" {
		t.Fatalf("folder auth = %+v", upload.Auth)
	}
	login, ok := findSaved(res.collections, "登录")
	if !ok || login.BodyType != "form" || !strings.Contains(login.Body, "user: bob") {
		t.Fatalf("login = %+v", login)
	}
	if login.Auth.Type != "oauth2" || login.Auth.OAuthTokenURL != "https://auth.example/token" ||
		login.Auth.OAuthGrant != "client_credentials" || login.Auth.OAuthScope != "read write" {
		t.Fatalf("oauth = %+v", login.Auth)
	}

	// YAML goes through the same decoder.
	yml, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	yres, err := parseOpenAPIFile(yml, "集合")
	if err != nil {
		t.Fatalf("YAML export does not import: %v", err)
	}
	if len(yres.collections) != 3 {
		t.Fatalf("YAML operations = %d", len(yres.collections))
	}
}

// TestOpenAPIExportVariableBase: a {{base}} server placeholder survives the
// export and keeps its query row.
func TestOpenAPIExportVariableBase(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.collections = []savedRequest{{
		Name: "变量地址", Method: "GET", URL: "{{base}}/users?x=1",
	}}
	raw, err := json.Marshal(m.buildOpenAPIDoc())
	if err != nil {
		t.Fatal(err)
	}
	res, err := parseOpenAPIFile(raw, "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 1 {
		t.Fatalf("operations = %d", len(res.collections))
	}
	got := res.collections[0]
	if got.URL != "{{base}}/users" {
		t.Fatalf("url = %q, want the variable base", got.URL)
	}
	if len(got.Params) != 1 || got.Params[0].Key != "x" || got.Params[0].Value != "1" {
		t.Fatalf("params = %+v", got.Params)
	}
}

// TestHARExportRoundTrip writes saved requests as HAR and reads them back:
// pages, query rows, enabled headers, auth and every body mode.
func TestHARExportRoundTrip(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.groups = []string{"站点 A", "站点 A/子"}
	m.collections = []savedRequest{
		{
			Name: "创建", Group: "站点 A", Method: "POST",
			URL:      "https://api.example.com/users",
			Params:   []kv{{Key: "page", Value: "2"}, {Key: "off", Value: "1", Disabled: true}},
			Headers:  []kv{{Key: "X-Test", Value: "yes"}, {Key: "X-Off", Value: "2", Disabled: true}},
			BodyType: "json", Body: `{"name":"Ada"}`,
			Auth: authConfig{Type: "basic", Username: "u", Password: "p"},
		},
		{
			Name: "表单", Group: "站点 A/子", Method: "POST",
			URL: "https://api.example.com/form", BodyType: "form", Body: "a: 1\nb: 2",
		},
		{
			Name: "上传", Method: "POST", URL: "https://api.example.com/up",
			BodyType: "form-data",
			FormFields: []formField{
				{Key: "note", Value: "hi"},
				{Key: "file", IsFile: true, FilePath: "C:\\tmp\\a.txt"},
			},
		},
	}
	doc := m.buildHARExport()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	res, err := parseHARFile(raw, "capture.har")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 3 {
		t.Fatalf("entries = %d, want 3", len(res.collections))
	}
	if !containsString(res.groups, "站点 A") || !containsString(res.groups, "站点 A/子") {
		t.Fatalf("pages = %v", res.groups)
	}
	create, ok := findSaved(res.collections, "创建")
	if !ok {
		t.Fatalf("missing 创建: %+v", res.collections)
	}
	if create.Group != "站点 A" || create.URL != "https://api.example.com/users" {
		t.Fatalf("create = %+v", create)
	}
	if len(create.Params) != 1 || create.Params[0].Key != "page" || create.Params[0].Value != "2" {
		t.Fatalf("params = %+v", create.Params)
	}
	if headerValue(create.Headers, "X-Test") != "yes" {
		t.Fatalf("headers = %+v", create.Headers)
	}
	if headerValue(create.Headers, "X-Off") != "" {
		t.Fatalf("disabled header leaked: %+v", create.Headers)
	}
	if headerValue(create.Headers, "Authorization") != "Basic dTpw" {
		t.Fatalf("auth header = %+v", create.Headers)
	}
	if create.BodyType != "json" || !strings.Contains(create.Body, "Ada") {
		t.Fatalf("json body = %+v", create)
	}
	form, ok := findSaved(res.collections, "表单")
	if !ok || form.Group != "站点 A/子" || form.BodyType != "form" ||
		!strings.Contains(form.Body, "a: 1") || !strings.Contains(form.Body, "b: 2") {
		t.Fatalf("form = %+v", form)
	}
	upload, ok := findSaved(res.collections, "上传")
	if !ok || upload.BodyType != "form-data" || len(upload.FormFields) != 2 {
		t.Fatalf("upload = %+v", upload)
	}
	if !upload.FormFields[1].IsFile {
		t.Fatalf("file field lost its kind: %+v", upload.FormFields)
	}
	// HAR has no ungrouped entries: anything outside a page lands in the
	// capture file's own folder, the importer's documented fallback.
	if upload.Group != "capture" {
		t.Fatalf("ungrouped request group = %q, want capture", upload.Group)
	}
}
