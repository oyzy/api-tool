package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDoRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"n":1}`)
	}))
	defer srv.Close()

	res, err := doRequest(context.Background(), &outgoing{Method: "GET", URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 200 {
		t.Fatalf("status = %d, want 200", res.Status)
	}
	if !strings.Contains(res.Body, `"ok": true`) {
		t.Fatalf("body = %q, want pretty JSON", res.Body)
	}
	if len(res.Headers) == 0 {
		t.Fatal("expected response headers")
	}
}

// TestBodyVarSubstitution: the request body carries {{var}} like the URL,
// params and headers do; unknown names stay visible instead of going empty.
func TestBodyVarSubstitution(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Write(b)
	}))
	defer srv.Close()

	res, err := doRequest(context.Background(), &outgoing{
		Method:   "POST",
		URL:      srv.URL,
		BodyType: "json",
		Body:     `{"name":"{{user}}","keep":"{{none}}"}`,
		Envs:     []kv{{Key: "user", Value: "张三"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Body, "张三") {
		t.Fatalf("body = %q, want the env value substituted", res.Body)
	}
	if !strings.Contains(res.Body, "{{none}}") {
		t.Fatalf("body = %q, an unknown variable must stay as written", res.Body)
	}
}

// TestAuthHelpers drives the auth panel end to end: Basic, Bearer and API Key
// each land as the header they stand for; {{var}} substitutes inside the
// credentials; a save round-trip keeps the config; the runner path
// (toOutgoing) synthesizes the same headers; and a hand-typed header wins over
// the panel.
func TestAuthHelpers(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = got[:0]
		got = append(got, r.Header.Get("Authorization"), r.Header.Get("X-API-Key"))
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	m := newModel()
	m.envSets = []envSet{{Name: "测试", Vars: []kv{{Key: "tok", Value: "abc123"}}}}
	m.activeEnvName = "测试"
	m.t().url = srv.URL

	// Basic
	m.t().auth = authConfig{Type: "basic", Username: "user", Password: "密 pass"}
	if _, err := doRequest(context.Background(), m.buildOutgoing()); err != nil {
		t.Fatal(err)
	}
	if got[0] != "Basic "+base64.StdEncoding.EncodeToString([]byte("user:密 pass")) {
		t.Fatalf("Authorization = %q, want Basic of user:密 pass", got[0])
	}

	// Bearer with an env variable in the token
	m.t().auth = authConfig{Type: "bearer", Token: "{{tok}}"}
	if _, err := doRequest(context.Background(), m.buildOutgoing()); err != nil {
		t.Fatal(err)
	}
	if got[0] != "Bearer abc123" {
		t.Fatalf("Authorization = %q, want Bearer abc123", got[0])
	}

	// API Key on a custom header
	m.t().auth = authConfig{Type: "apikey", Key: "X-API-Key", Value: "secret-值"}
	if _, err := doRequest(context.Background(), m.buildOutgoing()); err != nil {
		t.Fatal(err)
	}
	if got[1] != "secret-值" {
		t.Fatalf("X-API-Key = %q, want secret-值", got[1])
	}

	// a hand-typed Authorization header overrides the panel
	m.t().auth = authConfig{Type: "bearer", Token: "panel"}
	m.t().headers = []kv{{Key: "Authorization", Value: "hand-typed"}}
	o := m.buildOutgoing()
	if _, err := doRequest(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if got[0] != "hand-typed" {
		t.Fatalf("Authorization = %q, want the hand-typed header to win", got[0])
	}
	m.t().headers = nil

	// a save round-trip keeps the auth config
	m.t().auth = authConfig{Type: "basic", Username: "u", Password: "p"}
	s := m.t().toSaved("x")
	m2 := newModel()
	m2.t().applySaved(s)
	if m2.t().auth.Type != "basic" || m2.t().auth.Username != "u" {
		t.Fatalf("auth after round-trip = %+v", m2.t().auth)
	}

	// the collection runner synthesizes the same headers
	o = m.toOutgoing(s, true, nil)
	if o.Headers[0].Key != "Authorization" || !strings.HasPrefix(o.Headers[0].Value, "Basic ") {
		t.Fatalf("runner headers = %+v, want the Basic header first", o.Headers)
	}
}

func TestSendRequestThroughTheUI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello")
	}))
	defer srv.Close()

	m := newModel()
	driver := open(t, m)
	m.t().url = srv.URL
	m.t().method = "GET"

	click(t, driver, "发送")
	waitFor(t, driver, func() bool { return m.t().resp != nil && !m.t().sending })

	if m.t().resp.Status != 200 {
		t.Fatalf("status = %d, want 200", m.t().resp.Status)
	}
	if !strings.Contains(m.t().resp.Body, "hello") {
		t.Fatalf("body = %q, want hello", m.t().resp.Body)
	}
	if len(m.history) == 0 {
		t.Fatal("sending did not record a history entry")
	}
}

func TestAddParamAndHeader(t *testing.T) {
	m := newModel()
	driver := open(t, m)

	click(t, driver, "添加参数")
	waitFor(t, driver, func() bool { return len(m.t().params) == 1 })
	// The new row must actually show: a List without Grow collapses to zero
	// height and renders nothing (see kvPanel).
	if !onScreen(t, driver, "键") || !onScreen(t, driver, "值") {
		t.Fatal("the added param row is not visible")
	}

	click(t, driver, "请求头")
	click(t, driver, "添加请求头")
	waitFor(t, driver, func() bool { return len(m.t().headers) == 1 })
	if !onScreen(t, driver, "键") || !onScreen(t, driver, "值") {
		t.Fatal("the added header row is not visible")
	}
}

func TestGenerateCode(t *testing.T) {
	o := &outgoing{
		Method:   "POST",
		URL:      "https://api.example.com/x",
		Params:   []kv{{Key: "a", Value: "1"}},
		Headers:  []kv{{Key: "X-Token", Value: "abc"}},
		BodyType: "json",
		Body:     `{"k":1}`,
	}
	curl := generateCode("curl", o, true)
	if !strings.Contains(curl, "curl -X POST") || !strings.Contains(curl, "-H 'X-Token: abc'") || !strings.Contains(curl, "-L") {
		t.Fatalf("curl = %q", curl)
	}
	goCode := generateCode("go", o, true)
	if !strings.Contains(goCode, `http.NewRequest("POST"`) || !strings.Contains(goCode, "req.Header.Set(\"X-Token\", \"abc\")") {
		t.Fatalf("go = %q", goCode)
	}
	js := generateCode("javascript", o, true)
	if !strings.Contains(js, "fetch(") || !strings.Contains(js, "method: \"POST\"") {
		t.Fatalf("js = %q", js)
	}
	py := generateCode("python", o, true)
	if !strings.Contains(py, "requests.request") || !strings.Contains(py, "X-Token") {
		t.Fatalf("py = %q", py)
	}
}

func TestFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
			return
		}
		fmt.Fprint(w, "done")
	}))
	defer srv.Close()

	res, _ := doRequest(context.Background(), &outgoing{Method: "GET", URL: srv.URL + "/from", FollowRedirects: true})
	if res.Status != 200 {
		t.Fatalf("following: status = %d, want 200", res.Status)
	}
	res2, _ := doRequest(context.Background(), &outgoing{Method: "GET", URL: srv.URL + "/from", FollowRedirects: false})
	if res2.Status != 302 {
		t.Fatalf("not following: status = %d, want 302", res2.Status)
	}
}

func TestFormData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(10 << 20)
		v := r.FormValue("name")
		f, _, _ := r.FormFile("file")
		data, _ := io.ReadAll(f)
		fmt.Fprintf(w, "name=%s file=%s", v, string(data))
	}))
	defer srv.Close()

	file := filepath.Join(t.TempDir(), "up.txt")
	if err := os.WriteFile(file, []byte("hello-file"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := doRequest(context.Background(), &outgoing{
		Method:   "POST",
		URL:      srv.URL,
		BodyType: "form-data",
		FormFields: []formField{
			{Key: "name", Value: "alice"},
			{Key: "file", IsFile: true, FilePath: file},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Body, "name=alice") || !strings.Contains(res.Body, "file=hello-file") {
		t.Fatalf("body = %q", res.Body)
	}
}

func TestKVDisabled(t *testing.T) {
	var q, h string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, h = r.URL.RawQuery, r.Header.Get("X-Token")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	o := &outgoing{
		Method:  "GET",
		URL:     srv.URL,
		Params:  []kv{{Key: "on", Value: "1"}, {Key: "off", Value: "1", Disabled: true}},
		Headers: []kv{{Key: "X-Token", Value: "abc"}, {Key: "X-Off", Value: "1", Disabled: true}},
	}
	if _, err := doRequest(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "on=1") || strings.Contains(q, "off=1") {
		t.Fatalf("query = %q, want on=1 without off=1", q)
	}
	if h != "abc" {
		t.Fatalf("X-Token = %q, want abc", h)
	}

	// the generators skip the disabled rows too
	curl := generateCode("curl", o, false)
	if strings.Contains(curl, "off=1") || strings.Contains(curl, "X-Off") {
		t.Fatalf("curl = %q, want the disabled rows gone", curl)
	}
}

func TestURLParamsAutoFill(t *testing.T) {
	m := newModel()
	driver := open(t, m)
	m.t().params = []kv{{Key: "mine", Value: "keep"}}
	m.t().url = "https://api.example.com/list?page=2&size=10"
	m.invalidate()
	waitFor(t, driver, func() bool {
		return len(m.t().params) == 3 && m.t().params[0].Key == "mine" &&
			m.t().params[1].Key == "page" && m.t().params[1].Value == "2" &&
			m.t().params[2].Key == "size" && m.t().params[2].Value == "10"
	})

	// params that leave the URL leave the table; user rows stay untouched
	m.t().url = "https://api.example.com/list?page=3"
	m.invalidate()
	waitFor(t, driver, func() bool {
		return len(m.t().params) == 2 && m.t().params[0].Key == "mine" &&
			m.t().params[1].Key == "page" && m.t().params[1].Value == "3"
	})
}

func TestURLParamsBidirectional(t *testing.T) {
	m := newModel()
	driver := open(t, m)

	// a blank row is a slot: a URL with a query fills it instead of appending
	m.t().params = []kv{{}}
	m.t().url = "https://api.example.com/list?id=1"
	m.invalidate()
	waitFor(t, driver, func() bool {
		return len(m.t().params) == 1 && m.t().params[0].Key == "id" && m.t().params[0].Value == "1"
	})

	// editing the table writes the query back into the URL
	m.t().params = []kv{{Key: "id", Value: "2"}, {Key: "tag", Value: "x"}}
	m.invalidate()
	waitFor(t, driver, func() bool {
		return m.t().url == "https://api.example.com/list?id=2&tag=x"
	})

	// toggling a row off drops it from the URL, on brings it back
	m.t().params[1].Disabled = true
	m.invalidate()
	waitFor(t, driver, func() bool { return m.t().url == "https://api.example.com/list?id=2" })
	m.t().params[1].Disabled = false
	m.invalidate()
	waitFor(t, driver, func() bool { return m.t().url == "https://api.example.com/list?id=2&tag=x" })

	// editing the URL back to the bare path removes the URL-derived rows
	// (the URL is the source whenever it changes); user rows stay
	m.t().params = append(m.t().params, kv{Key: "mine", Value: "keep"})
	m.t().url = "https://api.example.com/list"
	m.invalidate()
	waitFor(t, driver, func() bool {
		return len(m.t().params) == 1 && m.t().params[0].Key == "mine"
	})
}

func TestChineseParams(t *testing.T) {
	var gotName string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotName = r.URL.Query().Get("name")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	m := newModel()
	driver := open(t, m)
	m.t().url = srv.URL + "/x"
	m.invalidate()
	waitFor(t, driver, func() bool { return m.t().urlSeen == m.t().url }) // the bare path settles

	// filling the table writes the query, 中文 readable — no %E9 mojibake
	m.t().params = []kv{{Key: "name", Value: "颠三"}}
	m.invalidate()
	waitFor(t, driver, func() bool {
		return strings.Contains(m.t().url, "name=颠三") && !strings.Contains(m.t().url, "%E9")
	})

	// and sending reaches the server with the value decoded
	click(t, driver, "发送")
	waitFor(t, driver, func() bool {
		return m.t().resp != nil && gotName == "颠三"
	})
}

func TestBodyJSONCheckAndFormat(t *testing.T) {
	m := newModel()
	m.t().bodyType = "json"

	// valid body
	m.t().body = `{"a":1,"b":[1,2]}`
	m.t().checkBodyJSON()
	if !m.t().bodyCheck.valid {
		t.Fatalf("check = %+v, want valid", m.t().bodyCheck)
	}

	// a positional syntax error is located
	m.t().body = "{\"a\":1 \"b\":2}"
	m.t().checkBodyJSON()
	if m.t().bodyCheck.valid {
		t.Fatal("invalid body reported valid")
	}
	if m.t().bodyCheck.line != 1 || m.t().bodyCheck.col != 8 {
		t.Fatalf("check = %+v, want the error at line 1 col 8", m.t().bodyCheck)
	}

	// 格式化 pretty-prints and the check turns valid again
	m.t().body = `{"a":1, "b":2}`
	m.formatBodyJSON()
	if m.t().body != "{\n  \"a\": 1,\n  \"b\": 2\n}" {
		t.Fatalf("formatted = %q", m.t().body)
	}
	if !m.t().bodyCheck.valid {
		t.Fatal("formatted body should be valid")
	}

	// an empty body is valid (no body)
	m.t().body = ""
	m.t().checkBodyJSON()
	if !m.t().bodyCheck.valid {
		t.Fatal("empty body should be valid")
	}

	// invalid bodies do not get mangled by 格式化
	m.t().body = `{"broken":`
	m.formatBodyJSON()
	if m.t().body != `{"broken":` {
		t.Fatalf("格式化 mangled an invalid body: %q", m.t().body)
	}
}

func TestCopyAsCurl(t *testing.T) {
	m := newModel()
	driver := open(t, m)
	m.collections = []savedRequest{
		{Name: "获取用户", Method: "GET", URL: "https://api.example.com/users?page=2"},
	}
	m.rebuildCollRows()
	m.invalidate()
	waitFor(t, driver, func() bool {
		for _, hit := range driver.Snapshot().Hits {
			if hit.Label == "获取用户" {
				return true
			}
		}
		return false
	})

	rightClick(t, driver, "获取用户")
	click(t, driver, "复制为")
	click(t, driver, "cURL")
	waitFor(t, driver, func() bool {
		clip := driver.Clipboard()
		return strings.Contains(clip, "curl -X GET") && strings.Contains(clip, "users?page=2")
	})
}

// TestAssertions drives the declarative checks: status, contains and JSON
// paths (with {{var}} in the needle, array indexing, missing paths, non-JSON
// bodies), the results landing in the tab after a response, and the config
// surviving a save round-trip.
func TestAssertions(t *testing.T) {
	envs := []kv{{Key: "code", Value: "200"}}
	resp := &httpResult{Status: 200, Body: `{"data":{"id":7,"name":"张三"},"tags":["a","b"]}`}

	// every kind passes; {{var}} substitutes in the needle
	rs := runAssertions([]assertion{
		{Kind: "status", Target: "{{code}}"},
		{Kind: "contains", Target: "张三"},
		{Kind: "json", Target: "data.id", Value: "7"},
		{Kind: "json", Target: "data.name", Value: "张三"},
		{Kind: "json", Target: "tags[1]", Value: "b"},
	}, envs, resp)
	if len(rs) != 5 {
		t.Fatalf("results = %d, want 5", len(rs))
	}
	for i, r := range rs {
		if !r.pass {
			t.Fatalf("assertion %d (%s) failed: %s", i, r.desc, r.detail)
		}
	}

	// every kind fails, with a detail that says what actually happened
	rs = runAssertions([]assertion{
		{Kind: "status", Target: "404"},
		{Kind: "contains", Target: "缺失的文本"},
		{Kind: "json", Target: "data.id", Value: "8"},
		{Kind: "json", Target: "data.missing.deep", Value: "x"},
	}, envs, resp)
	for i, r := range rs {
		if r.pass {
			t.Fatalf("assertion %d (%s) should have failed", i, r.desc)
		}
		if r.detail == "" {
			t.Fatalf("failed assertion %d (%s) has no detail", i, r.desc)
		}
	}
	if !strings.Contains(rs[3].detail, "路径不存在") {
		t.Fatalf("missing path detail = %q", rs[3].detail)
	}

	// a non-JSON body fails every path, a blank row is skipped
	rs = runAssertions([]assertion{
		{Kind: "json", Target: "data.id", Value: "7"},
		{Kind: "status", Target: "  "},
	}, envs, &httpResult{Status: 200, Body: "404 page not found"})
	if len(rs) != 1 || rs[0].pass || !strings.Contains(rs[0].detail, "不是 JSON") {
		t.Fatalf("non-JSON results = %+v", rs)
	}

	// the results land in the tab when the response does
	m := newModel()
	freshTabs(m) // earlier tests persist tabs; applyResult below targets tab 0
	m.t().assertions = []assertion{{Kind: "status", Target: "500"}}
	m.applyResult(0, *resp, nil)
	if len(m.tabs[0].assertResults) != 1 || m.tabs[0].assertResults[0].pass {
		t.Fatalf("assertResults after send = %+v, want one failure", m.tabs[0].assertResults)
	}

	// the collection runner counts assertion failures
	rr := runResult{}
	checked := runAssertions([]assertion{
		{Kind: "status", Target: "200"},
		{Kind: "json", Target: "data.id", Value: "8"},
	}, envs, resp)
	for _, cr := range checked {
		if !cr.pass {
			rr.assertFailed++
		}
	}
	rr.assertTotal = len(checked)
	if rr.assertTotal != 2 || rr.assertFailed != 1 {
		t.Fatalf("runner stats = %d/%d, want 2 total 1 failed", rr.assertFailed, rr.assertTotal)
	}
	if !strings.Contains(runStatusText(rr), "断言 1/2") {
		t.Fatalf("runStatusText = %q, want the assertion count", runStatusText(rr))
	}

	// a save round-trip keeps the assertions
	m.t().assertions = []assertion{{Kind: "json", Target: "data.id", Value: "7"}} // still the isolated tab 0
	s := m.t().toSaved("x")
	m2 := newModel()
	freshTabs(m2)
	m2.t().applySaved(s)
	if len(m2.t().assertions) != 1 || m2.t().assertions[0].Target != "data.id" {
		t.Fatalf("assertions after round-trip = %+v", m2.t().assertions)
	}
}

// TestPostmanAuth: Postman's auth blocks (request-level, collection-level
// inheritance, noauth, apikey-in-query) map onto our auth configs.
// TestDynamicVars: the {{$...}} built-ins evaluate fresh on every call, keep
// Postman's names, and an unknown $name stays visible instead of vanishing.
func TestDynamicVars(t *testing.T) {
	envs := []kv{{Key: "host", Value: "example.com"}}
	got := substituteVars("http://{{host}}/api?t={{$timestamp}}", envs)
	if !strings.HasPrefix(got, "http://example.com/api?t=") || strings.Contains(got, "{{$timestamp}}") {
		t.Fatalf("timestamp substitution = %q", got)
	}
	ts := substituteVars("{{$timestamp}}", nil)
	if n, err := strconv.ParseInt(ts, 10, 64); err != nil || len(ts) != 10 || n <= 0 {
		t.Fatalf("timestamp = %q, want a 10-digit epoch second", ts)
	}
	ms := substituteVars("{{$timestampMs}}", nil)
	if n, err := strconv.ParseInt(ms, 10, 64); err != nil || n < 1_000_000_000_000 {
		t.Fatalf("timestampMs = %q, want an epoch millisecond", ms)
	}
	u := substituteVars("{{$uuid}}", nil)
	if len(u) != 36 || u[8] != '-' || u[13] != '-' || u[14] != '4' || u[18] != '-' || u[23] != '-' {
		t.Fatalf("uuid = %q, want a v4 UUID", u)
	}
	if substituteVars("{{$guid}}", nil) == substituteVars("{{$guid}}", nil) {
		t.Fatal("two $guid calls produced the same value")
	}
	for i := 0; i < 50; i++ {
		n, err := strconv.Atoi(substituteVars("{{$randomInt(7,9)}}", nil))
		if err != nil || n < 7 || n > 9 {
			t.Fatalf("randomInt = %d (err %v), want within [7,9]", n, err)
		}
	}
	if s := substituteVars("{{$randomString(12)}}", nil); len(s) != 12 {
		t.Fatalf("randomString = %q, want 12 chars", s)
	}
	if s := substituteVars("{{$randomString}}", nil); len(s) != 8 {
		t.Fatalf("randomString default = %q, want 8 chars", s)
	}
	if got := substituteVars("{{$nope}}", nil); got != "{{$nope}}" {
		t.Fatalf("unknown dynamic var = %q, want left as-is", got)
	}
}

// TestComposeGraphQL: the editor's query and variables fold into the JSON body
// the wire expects; variables that do not parse go empty instead of blocking.
func TestComposeGraphQL(t *testing.T) {
	var m map[string]any
	got := composeGraphQL("query { user { name } }", `{"id": "7"}`)
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("composed body is not JSON: %v", err)
	}
	if m["query"] != "query { user { name } }" {
		t.Fatalf("query = %v", m["query"])
	}
	vars, ok := m["variables"].(map[string]any)
	if !ok || vars["id"] != "7" {
		t.Fatalf("variables = %v", m["variables"])
	}
	got = composeGraphQL("query { u }", `{"id": `)
	m = nil // a fresh map: Unmarshal merges into what is already there
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("invalid variables broke the body: %v", err)
	}
	if _, ok := m["variables"]; ok {
		t.Fatalf("invalid variables = %v, want omitted", m["variables"])
	}
}

// TestSaveVarSingleSend: a single send with a 存变量 assertion writes the
// extracted value into the active environment — not just the runner path.
func TestSaveVarSingleSend(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.t().assertions = []assertion{{Kind: "json", Target: "data.token", Save: true}}
	m.applyResult(0, httpResult{Status: 200, Body: `{"data":{"token":"T-42"}}`}, nil)
	var got string
	for _, v := range m.envSets[m.activeEnvIndex()].Vars {
		if v.Key == "token" {
			got = v.Value
		}
	}
	if got != "T-42" {
		t.Fatalf("env token = %q, want T-42", got)
	}
	// the next outgoing carries it: {{token}} resolves
	o := m.buildOutgoing()
	o.URL = "http://x/query/{{token}}"
	envs := o.Envs
	if v := envValue(envs, "token"); v != "T-42" {
		t.Fatalf("outgoing envs token = %q", v)
	}
	if s := substituteVars(o.URL, envs); s != "http://x/query/T-42" {
		t.Fatalf("substituted = %q", s)
	}
}

// TestBulkEdit: bulk text carries enabled rows only, and parsing round-trips.
func TestBulkEdit(t *testing.T) {
	items := []kv{{Key: "a", Value: "1"}, {Key: "off", Value: "x", Disabled: true}, {Key: "b", Value: "2"}}
	if text := buildBulkText(items); text != "a: 1\nb: 2\n" {
		t.Fatalf("bulk text = %q, want the enabled rows only", text)
	}
	got := parseBulkLines("a: 1\n\nno colon\n  spaced : value \nempty:")
	if len(got) != 3 || got[0].Key != "a" || got[0].Value != "1" ||
		got[1].Key != "spaced" || got[1].Value != "value" ||
		got[2].Key != "empty" || got[2].Value != "" {
		t.Fatalf("parsed = %+v", got)
	}
}

// TestAddAssertionFromResponse: the right-click action appends a JSON-path
// assertion (prefilled with the current value) and opens the 断言 editor.
func TestAddAssertionFromResponse(t *testing.T) {
	m := newModel()
	freshTabs(m)
	m.applyResult(0, httpResult{Status: 200, Body: `{"data":{"token":"abc123"}}`}, nil)

	// the tree starts with nested branches collapsed: open data (row 1) so the
	// token member becomes visible at row 2
	m.t().jsonRows[1].open = true
	m.t().rebuildJSONRows()

	path, leaf, ok := m.t().jsonPathOf(2) // row 2 = the data.token member
	if !ok || path != "data.token" || leaf != "token" {
		t.Fatalf("path = %q leaf = %q", path, leaf)
	}
	if got := m.t().jsonRows[2].jsonRawValue(); got != "abc123" {
		t.Fatalf("raw value = %q", got)
	}

	m.addAssertionFromResponse(2)
	if len(m.t().assertions) != 1 || m.t().assertions[0].Target != "data.token" || m.t().assertions[0].Value != "abc123" {
		t.Fatalf("assertion = %+v", m.t().assertions)
	}
	if m.t().reqTab != "断言" {
		t.Fatalf("reqTab = %q, want 断言", m.t().reqTab)
	}
}
