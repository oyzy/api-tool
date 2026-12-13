package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func findSaved(rs []savedRequest, name string) (savedRequest, bool) {
	for _, s := range rs {
		if s.Name == name {
			return s, true
		}
	}
	return savedRequest{}, false
}

func findExportRequest(items []pmExportItem, name string) *pmExportRequest {
	for _, it := range items {
		if it.Request != nil && it.Name == name {
			return it.Request
		}
		if req := findExportRequest(it.Item, name); req != nil {
			return req
		}
	}
	return nil
}

// TestHARImport maps a browser capture: pages become folders, query rows split
// out, transport headers disappear, JSON and form bodies keep their type.
func TestHARImport(t *testing.T) {
	data := `{
  "log": {
    "version": "1.2",
    "pages": [{"id": "p1", "title": "站点 A"}],
    "entries": [
      {
        "pageref": "p1",
        "request": {
          "method": "POST",
          "url": "https://api.example.com/users?page=2&q=a%20b",
          "headers": [
            {"name": "Host", "value": "api.example.com"},
            {"name": "Content-Type", "value": "application/json"},
            {"name": "X-Test", "value": "yes"}
          ],
          "postData": {"mimeType": "application/json", "text": "{\"name\":\"Ada\"}"}
        }
      },
      {
        "pageref": "p1",
        "request": {"method": "GET", "url": "https://api.example.com/users/7", "headers": []}
      },
      {
        "request": {
          "method": "PUT",
          "url": "https://other.example.com/x",
          "headers": [],
          "postData": {
            "mimeType": "application/x-www-form-urlencoded",
            "params": [{"name": "a", "value": "1"}, {"name": "b", "value": "2"}]
          }
        }
      }
    ]
  }
}`
	res, err := parseHARFile([]byte(data), "capture.har")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 3 {
		t.Fatalf("entries = %d, want 3", len(res.collections))
	}
	if len(res.groups) != 2 || res.groups[0] != "站点 A" || res.groups[1] != "capture" {
		t.Fatalf("groups = %v", res.groups)
	}
	post := res.collections[0]
	if post.Name != "POST /users" || post.Group != "站点 A" {
		t.Fatalf("post = %+v", post)
	}
	if post.URL != "https://api.example.com/users" {
		t.Fatalf("url = %q", post.URL)
	}
	if len(post.Params) != 2 || post.Params[0].Key != "page" || post.Params[0].Value != "2" ||
		post.Params[1].Key != "q" || post.Params[1].Value != "a b" {
		t.Fatalf("params = %+v", post.Params)
	}
	if len(post.Headers) != 2 || post.Headers[0].Key != "Content-Type" || post.Headers[1].Key != "X-Test" {
		t.Fatalf("headers = %+v", post.Headers)
	}
	if post.BodyType != "json" || !strings.Contains(post.Body, `"name":"Ada"`) {
		t.Fatalf("body = %q type=%q", post.Body, post.BodyType)
	}
	form := res.collections[2]
	if form.BodyType != "form" || !strings.Contains(form.Body, "a: 1") || !strings.Contains(form.Body, "b: 2") {
		t.Fatalf("form body = %q type=%q", form.Body, form.BodyType)
	}
}

// TestOpenAPIImportJSON maps servers, path/query/header parameters, schema
// examples, tags and bearer auth from an OpenAPI 3 document.
func TestOpenAPIImportJSON(t *testing.T) {
	data := `{
  "openapi": "3.0.3",
  "info": {"title": "Pet API"},
  "servers": [{"url": "https://api.example.com/{version}", "variables": {"version": {"default": "v1"}}}],
  "paths": {
    "/owners/{owner}": {
      "get": {"summary": "Owner", "tags": ["Pets"]}
    },
    "/pets/{petId}": {
      "parameters": [
        {"name": "petId", "in": "path", "required": true, "schema": {"type": "string", "example": "42"}}
      ],
      "get": {
        "summary": "Get a pet",
        "tags": ["Pets"],
        "parameters": [
          {"name": "verbose", "in": "query", "schema": {"type": "boolean", "default": true}},
          {"name": "X-Trace", "in": "header", "example": "trace-1"}
        ],
        "security": [{"bearerAuth": []}]
      },
      "post": {
        "operationId": "createPet",
        "tags": ["Pets"],
        "requestBody": {
          "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Pet"}}}
        },
        "security": []
      }
    }
  },
  "components": {
    "schemas": {
      "Pet": {
        "type": "object",
        "properties": {
          "name": {"type": "string", "example": "Ada"},
          "age": {"type": "integer"},
          "tags": {"type": "array", "items": {"type": "string"}}
        }
      }
    },
    "securitySchemes": {"bearerAuth": {"type": "http", "scheme": "bearer"}}
  }
}`
	res, err := parseOpenAPIFile([]byte(data), "pets")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 3 {
		t.Fatalf("operations = %d, want 3", len(res.collections))
	}
	if len(res.groups) != 1 || res.groups[0] != "Pets" {
		t.Fatalf("groups = %v", res.groups)
	}
	get, ok := findSaved(res.collections, "Get a pet")
	if !ok {
		t.Fatalf("missing GET: %+v", res.collections)
	}
	if get.URL != "https://api.example.com/v1/pets/42" {
		t.Fatalf("get url = %q", get.URL)
	}
	if len(get.Params) != 1 || get.Params[0].Key != "verbose" || get.Params[0].Value != "true" {
		t.Fatalf("get params = %+v", get.Params)
	}
	if len(get.Headers) != 1 || get.Headers[0].Key != "X-Trace" || get.Headers[0].Value != "trace-1" {
		t.Fatalf("get headers = %+v", get.Headers)
	}
	if get.Auth.Type != "bearer" {
		t.Fatalf("get auth = %+v", get.Auth)
	}
	owner, ok := findSaved(res.collections, "Owner")
	if !ok || owner.URL != "https://api.example.com/v1/owners/{{owner}}" {
		t.Fatalf("owner = %+v", owner)
	}
	post, ok := findSaved(res.collections, "createPet")
	if !ok {
		t.Fatalf("missing POST: %+v", res.collections)
	}
	if post.URL != "https://api.example.com/v1/pets/42" {
		t.Fatalf("post url = %q", post.URL)
	}
	if post.BodyType != "json" || !strings.Contains(post.Body, `"name": "Ada"`) ||
		!strings.Contains(post.Body, `"age": 0`) || !strings.Contains(post.Body, `"string"`) {
		t.Fatalf("post body = %s", post.Body)
	}
	if post.Auth.Type != "" {
		t.Fatalf("POST security [] must disable auth: %+v", post.Auth)
	}
}

// TestOpenAPIImportYAML: YAML documents decode through the same mapping.
func TestOpenAPIImportYAML(t *testing.T) {
	data := `openapi: 3.0.0
info:
  title: YAML API
servers:
  - url: https://y.example.com
paths:
  /ping:
    get:
      summary: Ping
      tags: [Health]
`
	res, err := parseOpenAPIFile([]byte(data), "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 1 {
		t.Fatalf("operations = %d", len(res.collections))
	}
	s := res.collections[0]
	if s.URL != "https://y.example.com/ping" || s.Group != "Health" || s.Name != "Ping" {
		t.Fatalf("request = %+v", s)
	}
}

// TestSwagger2Import covers the older document shape: host/basePath, basic
// auth and formData parameters.
func TestSwagger2Import(t *testing.T) {
	data := `{
  "swagger": "2.0",
  "info": {"title": "Old API"},
  "host": "api.old.com",
  "basePath": "/v2",
  "schemes": ["http"],
  "paths": {
    "/login": {
      "post": {
        "summary": "Login",
        "parameters": [
          {"name": "body", "in": "body", "schema": {"type": "object", "properties": {
            "user": {"type": "string", "example": "bob"},
            "pass": {"type": "string"}
          }}}
        ],
        "security": [{"basicAuth": []}]
      }
    },
    "/upload": {
      "post": {
        "summary": "Upload",
        "consumes": ["multipart/form-data"],
        "parameters": [
          {"name": "file", "in": "formData", "type": "file"},
          {"name": "note", "in": "formData", "type": "string", "default": "hi"}
        ]
      }
    }
  },
  "securityDefinitions": {"basicAuth": {"type": "basic"}}
}`
	res, err := parseOpenAPIFile([]byte(data), "old")
	if err != nil {
		t.Fatal(err)
	}
	login, ok := findSaved(res.collections, "Login")
	if !ok {
		t.Fatalf("missing login: %+v", res.collections)
	}
	if login.URL != "http://api.old.com/v2/login" {
		t.Fatalf("login url = %q", login.URL)
	}
	if login.BodyType != "json" || !strings.Contains(login.Body, `"user": "bob"`) ||
		!strings.Contains(login.Body, `"pass": "string"`) {
		t.Fatalf("login body = %s", login.Body)
	}
	if login.Auth.Type != "basic" {
		t.Fatalf("login auth = %+v", login.Auth)
	}
	upload, ok := findSaved(res.collections, "Upload")
	if !ok {
		t.Fatalf("missing upload: %+v", res.collections)
	}
	if upload.BodyType != "form-data" || len(upload.FormFields) != 2 {
		t.Fatalf("upload body = %+v", upload)
	}
	if upload.FormFields[1].Key != "note" || upload.FormFields[1].Value != "hi" {
		t.Fatalf("upload fields = %+v", upload.FormFields)
	}
}

// TestPostmanExportRoundTrip writes a workspace as Postman v2.1 and reads it
// back through our own importer: folders, disabled rows, all body modes and
// every auth kind must survive.
func TestPostmanExportRoundTrip(t *testing.T) {
	groups := []string{"用户/管理", "空分组"}
	collections := []savedRequest{
		{
			Name: "创建用户", Group: "用户/管理", Method: "POST", URL: "https://api.example.com/users",
			Params:   []kv{{Key: "q", Value: "张 三"}, {Key: "skip", Value: "1", Disabled: true}},
			Headers:  []kv{{Key: "X-Test", Value: "1"}, {Key: "X-Off", Value: "2", Disabled: true}},
			BodyType: "json", Body: `{"name":"{{name}}"}`,
			Auth: authConfig{Type: "basic", Username: "u", Password: "p"},
		},
		{
			Name: "上传", Group: "用户", Method: "POST", URL: "https://api.example.com/upload",
			BodyType: "form-data", FormFields: []formField{
				{Key: "f", Value: "v"},
				{Key: "skip", Value: "x", Disabled: true},
			},
		},
		{
			Name: "GraphQL", Method: "POST", URL: "https://api.example.com/graphql",
			BodyType: "graphql", GqlQuery: "query { ping }", GqlVars: `{"id":1}`,
			Auth: authConfig{
				Type: "oauth2", OAuthGrant: "client_credentials",
				OAuthTokenURL: "https://auth.example.com/token",
				OAuthClientID: "cid", OAuthClientSecret: "sec", OAuthScope: "read write",
			},
		},
		{
			Name: "表单", Method: "POST", URL: "https://api.example.com/form",
			BodyType: "form", Body: "a: 1\nb: 2",
		},
	}

	doc := buildPostmanCollection("测试集合", groups, collections, nil)
	if doc.Info.Schema != pmCollectionSchema {
		t.Fatalf("schema = %q", doc.Info.Schema)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	req := findExportRequest(doc.Item, "创建用户")
	if req == nil {
		t.Fatal("missing exported request")
	}
	if req.URL.Raw == "" || strings.Contains(req.URL.Raw, "skip=1") {
		t.Fatalf("raw URL = %q, disabled params must stay out", req.URL.Raw)
	}
	if len(req.URL.Query) != 2 || req.URL.Query[1].Disabled != true {
		t.Fatalf("exported query = %+v", req.URL.Query)
	}
	if !strings.Contains(req.URL.Raw, "q=%E5%BC%A0+%E4%B8%89") {
		t.Fatalf("raw URL = %q, placeholder encoding changed", req.URL.Raw)
	}

	res, err := parsePostmanFile(raw, "roundtrip")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.collections) != 4 {
		t.Fatalf("round-trip requests = %d, want 4", len(res.collections))
	}
	for _, want := range []string{"用户", "用户/管理", "空分组"} {
		if !containsString(res.groups, want) {
			t.Fatalf("groups = %v, missing %q", res.groups, want)
		}
	}
	create, ok := findSaved(res.collections, "创建用户")
	if !ok {
		t.Fatalf("missing created user: %+v", res.collections)
	}
	if create.Group != "用户/管理" || create.URL != "https://api.example.com/users" {
		t.Fatalf("created = %+v", create)
	}
	if len(create.Params) != 2 || !create.Params[1].Disabled {
		t.Fatalf("created params = %+v", create.Params)
	}
	if len(create.Headers) != 2 || !create.Headers[1].Disabled {
		t.Fatalf("created headers = %+v", create.Headers)
	}
	if create.BodyType != "json" || create.Body != `{"name":"{{name}}"}` {
		t.Fatalf("created body = %q type=%q", create.Body, create.BodyType)
	}
	if create.Auth.Type != "basic" || create.Auth.Username != "u" || create.Auth.Password != "p" {
		t.Fatalf("created auth = %+v", create.Auth)
	}
	upload, ok := findSaved(res.collections, "上传")
	if !ok || upload.BodyType != "form-data" || len(upload.FormFields) != 2 || !upload.FormFields[1].Disabled {
		t.Fatalf("upload = %+v", upload)
	}
	gql, ok := findSaved(res.collections, "GraphQL")
	if !ok || gql.BodyType != "graphql" || gql.GqlQuery != "query { ping }" || gql.GqlVars != `{"id":1}` {
		t.Fatalf("graphql = %+v", gql)
	}
	if gql.Auth.Type != "oauth2" || gql.Auth.OAuthGrant != "client_credentials" ||
		gql.Auth.OAuthTokenURL != "https://auth.example.com/token" ||
		gql.Auth.OAuthClientID != "cid" || gql.Auth.OAuthClientSecret != "sec" ||
		gql.Auth.OAuthScope != "read write" {
		t.Fatalf("oauth round-trip = %+v", gql.Auth)
	}
	form, ok := findSaved(res.collections, "表单")
	if !ok || form.BodyType != "form" || !strings.Contains(form.Body, "a: 1") || !strings.Contains(form.Body, "b: 2") {
		t.Fatalf("form = %+v", form)
	}
}
