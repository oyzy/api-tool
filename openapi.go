package main

// openapi.go imports OpenAPI 3.x and Swagger 2.0 documents, in JSON or YAML.
// The mapping is deliberately pragmatic: servers become absolute URLs, path
// parameters become {{variables}} when the document gives no example, tags
// become folders, JSON/form request bodies are synthesized from their schemas,
// and the first supported security scheme becomes the request's auth panel
// configuration.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type oaDocument struct {
	OpenAPI string `json:"openapi"`
	Swagger string `json:"swagger"`
	Info    struct {
		Title string `json:"title"`
	} `json:"info"`
	Servers    []oaServer            `json:"servers"`
	Host       string                `json:"host"`
	BasePath   string                `json:"basePath"`
	Schemes    []string              `json:"schemes"`
	Consumes   []string              `json:"consumes"`
	Paths      map[string]oaPathItem `json:"paths"`
	Components struct {
		Schemas         map[string]oaSchema         `json:"schemas"`
		SecuritySchemes map[string]oaSecurityScheme `json:"securitySchemes"`
		Parameters      map[string]oaParameter      `json:"parameters"`
		RequestBodies   map[string]oaRequestBody    `json:"requestBodies"`
	} `json:"components"`
	Definitions         map[string]oaSchema         `json:"definitions"`
	Parameters          map[string]oaParameter      `json:"parameters"`
	SecurityDefinitions map[string]oaSecurityScheme `json:"securityDefinitions"`
	Security            []map[string][]string       `json:"security"`
}

type oaServer struct {
	URL       string                 `json:"url"`
	Variables map[string]oaServerVar `json:"variables"`
}

type oaServerVar struct {
	Default string   `json:"default"`
	Enum    []string `json:"enum"`
}

type oaPathItem struct {
	Ref        string        `json:"$ref"`
	Parameters []oaParameter `json:"parameters"`
	Get        *oaOperation  `json:"get"`
	Put        *oaOperation  `json:"put"`
	Post       *oaOperation  `json:"post"`
	Delete     *oaOperation  `json:"delete"`
	Options    *oaOperation  `json:"options"`
	Head       *oaOperation  `json:"head"`
	Patch      *oaOperation  `json:"patch"`
	Trace      *oaOperation  `json:"trace"`
}

type oaOperation struct {
	OperationID   string                 `json:"operationId"`
	Summary       string                 `json:"summary"`
	Tags          []string               `json:"tags"`
	Parameters    []oaParameter          `json:"parameters"`
	RequestBody   *oaRequestBody         `json:"requestBody"`
	Security      *[]map[string][]string `json:"security"`
	Consumes      []string               `json:"consumes"`
	XAPIToolGroup string                 `json:"x-apitool-group"` // exact nested folder from our own export
}

type oaParameter struct {
	Ref      string               `json:"$ref"`
	Name     string               `json:"name"`
	In       string               `json:"in"`
	Required bool                 `json:"required"`
	Example  any                  `json:"example"`
	Examples map[string]oaExample `json:"examples"`
	Schema   *oaSchema            `json:"schema"`
	// Swagger 2 puts the type on the parameter itself.
	Type    string    `json:"type"`
	Format  string    `json:"format"`
	Default any       `json:"default"`
	Enum    []any     `json:"enum"`
	Items   *oaSchema `json:"items"`
}

type oaSchema struct {
	Ref        string              `json:"$ref"`
	Type       string              `json:"type"`
	Format     string              `json:"format"`
	Example    any                 `json:"example"`
	Default    any                 `json:"default"`
	Enum       []any               `json:"enum"`
	Properties map[string]oaSchema `json:"properties"`
	Items      *oaSchema           `json:"items"`
}

type oaRequestBody struct {
	Ref     string                 `json:"$ref"`
	Content map[string]oaMediaType `json:"content"`
}

type oaMediaType struct {
	Schema   *oaSchema            `json:"schema"`
	Example  any                  `json:"example"`
	Examples map[string]oaExample `json:"examples"`
}

type oaExample struct {
	Value any `json:"value"`
}

type oaSecurityScheme struct {
	Type             string            `json:"type"`
	Scheme           string            `json:"scheme"`
	Name             string            `json:"name"`
	In               string            `json:"in"`
	Flow             string            `json:"flow"` // Swagger 2
	AuthorizationURL string            `json:"authorizationUrl"`
	TokenURL         string            `json:"tokenUrl"`
	Scopes           map[string]string `json:"scopes"`
	Flows            struct {
		Implicit          oaFlow `json:"implicit"`
		Password          oaFlow `json:"password"`
		ClientCredentials oaFlow `json:"clientCredentials"`
		AuthorizationCode oaFlow `json:"authorizationCode"`
	} `json:"flows"`
}

type oaFlow struct {
	AuthorizationURL string            `json:"authorizationUrl"`
	TokenURL         string            `json:"tokenUrl"`
	Scopes           map[string]string `json:"scopes"`
}

// parseOpenAPIFile detects an OpenAPI/Swagger document and maps its operations
// into collection entries. Both JSON and YAML decode to the same structs.
func parseOpenAPIFile(data []byte, fallbackName string) (importResult, error) {
	raw, err := oaDecode(data)
	if err != nil {
		return importResult{}, err
	}
	var doc oaDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return importResult{}, fmt.Errorf("不是有效的 OpenAPI JSON/YAML: %w", err)
	}
	if doc.OpenAPI == "" && doc.Swagger == "" {
		return importResult{}, fmt.Errorf("不是 OpenAPI/Swagger 文档")
	}
	if len(doc.Paths) == 0 {
		return importResult{}, fmt.Errorf("OpenAPI 文档没有 paths")
	}
	b := &oaBuilder{doc: doc}
	b.title = sanitizePMGroup(doc.Info.Title)
	if b.title == "" {
		b.title = sanitizePMGroup(fallbackName)
	}
	base := b.baseURL()
	var res importResult
	for _, path := range sortedKeys(doc.Paths) {
		item := doc.Paths[path]
		for _, m := range oaMethods(item) {
			op := m.op
			if op == nil {
				continue
			}
			group := b.title
			if g := oaGroupName(op.XAPIToolGroup); g != "" {
				group = g
			} else if len(op.Tags) > 0 {
				if tag := sanitizePMGroup(op.Tags[0]); tag != "" {
					group = tag
				}
			}
			s := savedRequest{
				Name:   oaOperationName(m.name, path, op),
				Group:  group,
				Method: m.name,
				URL:    base + path,
				Auth:   b.authFor(op),
			}
			b.applyParameters(&s, path, item, op)
			b.applyBody(&s, doc, op)
			if group != "" && !containsString(res.groups, group) {
				res.groups = append(res.groups, group)
			}
			res.collections = append(res.collections, s)
		}
	}
	if len(res.collections) == 0 {
		return importResult{}, fmt.Errorf("OpenAPI 文档里没有可导入的操作")
	}
	return res, nil
}

type oaMethod struct {
	name string
	op   *oaOperation
}

func oaMethods(item oaPathItem) []oaMethod {
	return []oaMethod{
		{"GET", item.Get}, {"POST", item.Post}, {"PUT", item.Put},
		{"PATCH", item.Patch}, {"DELETE", item.Delete},
		{"HEAD", item.Head}, {"OPTIONS", item.Options}, {"TRACE", item.Trace},
	}
}

// oaGroupName restores a nested folder path from our x-apitool-group
// extension; each segment keeps the same sanitization as a tag.
func oaGroupName(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	var parts []string
	for _, seg := range strings.Split(path, "/") {
		if seg = sanitizePMGroup(seg); seg != "" {
			parts = append(parts, seg)
		}
	}
	return strings.Join(parts, "/")
}

func oaOperationName(method, path string, op *oaOperation) string {
	if s := strings.TrimSpace(op.Summary); s != "" {
		return s
	}
	if s := strings.TrimSpace(op.OperationID); s != "" {
		return s
	}
	return method + " " + path
}

type oaBuilder struct {
	doc   oaDocument
	title string
}

// baseURL is the first server's URL with its variables expanded, or Swagger
// 2's scheme://host/basePath; an unresolved server variable becomes {{var}}.
func (b *oaBuilder) baseURL() string {
	if len(b.doc.Servers) > 0 {
		s := b.doc.Servers[0].URL
		for name, v := range b.doc.Servers[0].Variables {
			val := strings.TrimSpace(v.Default)
			if val == "" && len(v.Enum) > 0 {
				val = v.Enum[0]
			}
			if val == "" {
				s = strings.ReplaceAll(s, "{"+name+"}", "{{"+name+"}}")
			} else {
				s = strings.ReplaceAll(s, "{"+name+"}", val)
			}
		}
		return strings.TrimRight(s, "/")
	}
	if b.doc.Swagger != "" && b.doc.Host != "" {
		scheme := "https"
		if len(b.doc.Schemes) > 0 && b.doc.Schemes[0] != "" {
			scheme = b.doc.Schemes[0]
		}
		return scheme + "://" + b.doc.Host + strings.TrimRight(b.doc.BasePath, "/")
	}
	return strings.TrimRight(b.doc.BasePath, "/")
}

var oaPathVar = regexp.MustCompile(`\{([^{}/]+)\}`)

// oaPathPlaceholders turns a spec's {name} into the editor's {{name}}, while
// leaving a base URL that already uses {{name}} alone.
func oaPathPlaceholders(path string) string {
	const open = "\x00"
	path = strings.ReplaceAll(path, "{{", open)
	path = oaPathVar.ReplaceAllString(path, "{{$1}}")
	return strings.ReplaceAll(path, open, "{{")
}

// applyParameters fills the URL's path placeholders, the query table and the
// header table. Path-level parameters are overridden by operation-level ones
// with the same name and location, as the spec says.
func (b *oaBuilder) applyParameters(s *savedRequest, path string, item oaPathItem, op *oaOperation) {
	params := b.mergeParameters(item.Parameters, op.Parameters)
	url := s.URL
	for _, p := range params {
		if p.In != "path" && p.In != "query" && p.In != "header" {
			continue
		}
		val, ok := b.paramValue(p)
		if p.In == "path" {
			if ok {
				url = strings.ReplaceAll(url, "{"+p.Name+"}", val)
			}
			continue
		}
		if !ok {
			val = "{{" + p.Name + "}}"
		}
		if p.In == "query" {
			s.Params = append(s.Params, kv{Key: p.Name, Value: val})
		} else {
			s.Headers = append(s.Headers, kv{Key: p.Name, Value: val})
		}
	}
	// whatever the document did not give an example for stays editable
	url = oaPathPlaceholders(url)
	s.URL = url
}

func (b *oaBuilder) mergeParameters(pathLevel, opLevel []oaParameter) []oaParameter {
	var out []oaParameter
	for _, p := range pathLevel {
		out = append(out, b.resolveParam(p))
	}
	for _, p := range opLevel {
		p = b.resolveParam(p)
		replaced := false
		for i := range out {
			if out[i].Name == p.Name && out[i].In == p.In {
				out[i] = p
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, p)
		}
	}
	return out
}

func (b *oaBuilder) resolveParam(p oaParameter) oaParameter {
	if !strings.HasPrefix(p.Ref, "#/") {
		return p
	}
	name := refTail(p.Ref)
	if v, ok := b.doc.Components.Parameters[name]; ok {
		return v
	}
	if v, ok := b.doc.Parameters[name]; ok {
		return v
	}
	return p
}

// paramValue returns only a value the document actually stated — example,
// named example, default, or enum. A missing value stays a {{placeholder}}, so
// the user sees what to fill in instead of a fabricated one.
func (b *oaBuilder) paramValue(p oaParameter) (string, bool) {
	if p.Example != nil {
		return anyString(p.Example), true
	}
	if len(p.Examples) > 0 {
		for _, k := range sortedKeys(p.Examples) {
			if v := p.Examples[k].Value; v != nil {
				return anyString(v), true
			}
		}
	}
	if p.Schema != nil {
		if v, ok := b.explicitValue(p.Schema); ok {
			return anyString(v), true
		}
	}
	if p.Default != nil {
		return anyString(p.Default), true
	}
	if len(p.Enum) > 0 {
		return anyString(p.Enum[0]), true
	}
	return "", false
}

// explicitValue follows $refs and returns a stated example/default/enum only.
func (b *oaBuilder) explicitValue(s *oaSchema) (any, bool) {
	for depth := 0; s != nil && depth < 8; depth++ {
		if s.Example != nil {
			return s.Example, true
		}
		if s.Default != nil {
			return s.Default, true
		}
		if len(s.Enum) > 0 {
			return s.Enum[0], true
		}
		next := b.schema(s.Ref)
		if next == s || next == nil {
			return nil, false
		}
		s = next
	}
	return nil, false
}

// applyBody builds the request body: OpenAPI 3 requestBody content first, then
// Swagger 2 body/formData parameters. JSON bodies are synthesized from their
// schema, so a documented shape becomes an editable example.
func (b *oaBuilder) applyBody(s *savedRequest, doc oaDocument, op *oaOperation) {
	if rb := op.RequestBody; rb != nil {
		if rb.Ref != "" {
			if v, ok := doc.Components.RequestBodies[refTail(rb.Ref)]; ok {
				rb = &v
			}
		}
		if len(rb.Content) > 0 {
			b.applyMedia(s, rb.Content)
			return
		}
	}
	// Swagger 2: body and formData live among the parameters.
	var bodyParam *oaParameter
	var form []oaParameter
	for i := range op.Parameters {
		p := b.resolveParam(op.Parameters[i])
		switch p.In {
		case "body":
			bodyParam = &p
		case "formData":
			form = append(form, p)
		}
	}
	if bodyParam != nil && bodyParam.Schema != nil {
		if v := b.exampleFor(bodyParam.Schema, 0); v != nil {
			s.BodyType = "json"
			s.Body = prettyJSON(v)
		}
		return
	}
	if len(form) > 0 {
		multipart := oaConsumes(doc.Consumes, op.Consumes, false)
		if multipart {
			s.BodyType = "form-data"
			for _, p := range form {
				val, ok := b.paramValue(p)
				if !ok {
					val = "{{" + p.Name + "}}"
				}
				s.FormFields = append(s.FormFields, formField{Key: p.Name, Value: val})
			}
		} else {
			s.BodyType = "form"
			var lines []string
			for _, p := range form {
				val, ok := b.paramValue(p)
				if !ok {
					val = "{{" + p.Name + "}}"
				}
				lines = append(lines, p.Name+": "+val)
			}
			s.Body = strings.Join(lines, "\n")
		}
	}
}

// applyMedia picks the most useful content type: JSON, then urlencoded form,
// then multipart, then the first one the document lists.
func (b *oaBuilder) applyMedia(s *savedRequest, content map[string]oaMediaType) {
	kind, media := pickOAMedia(content)
	switch kind {
	case "json":
		var v any
		switch {
		case media.Example != nil:
			v = media.Example
		case len(media.Examples) > 0:
			for _, k := range sortedKeys(media.Examples) {
				if v = media.Examples[k].Value; v != nil {
					break
				}
			}
		}
		if v == nil {
			v = b.exampleFor(media.Schema, 0)
		}
		s.BodyType = "json"
		if v != nil {
			s.Body = prettyJSON(v)
		}
	case "form", "form-data":
		vals := b.objectValues(media.Schema, media.Example, media.Examples)
		if kind == "form-data" {
			s.BodyType = "form-data"
			for _, k := range sortedKeys(vals) {
				s.FormFields = append(s.FormFields, formField{Key: k, Value: vals[k]})
			}
			return
		}
		s.BodyType = "form"
		var lines []string
		for _, k := range sortedKeys(vals) {
			lines = append(lines, k+": "+vals[k])
		}
		s.Body = strings.Join(lines, "\n")
	default:
		var v any
		switch {
		case media.Example != nil:
			v = media.Example
		case len(media.Examples) > 0:
			for _, k := range sortedKeys(media.Examples) {
				if v = media.Examples[k].Value; v != nil {
					break
				}
			}
		}
		if v == nil {
			if vv, ok := b.explicitValue(media.Schema); ok {
				v = vv
			}
		}
		if v != nil {
			s.BodyType = "text"
			s.Body = anyString(v)
		}
	}
}

// pickOAMedia classifies a content map and returns the chosen media type.
func pickOAMedia(content map[string]oaMediaType) (string, oaMediaType) {
	if mt, ok := content["application/json"]; ok {
		return "json", mt
	}
	keys := sortedKeys(content)
	for _, k := range keys {
		if strings.Contains(strings.ToLower(k), "json") {
			return "json", content[k]
		}
	}
	for _, k := range keys {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "x-www-form-urlencoded") {
			return "form", content[k]
		}
	}
	for _, k := range keys {
		if strings.Contains(strings.ToLower(k), "multipart/form-data") {
			return "form-data", content[k]
		}
	}
	if len(keys) > 0 {
		return "text", content[keys[0]]
	}
	return "", oaMediaType{}
}

// objectValues flattens a form schema (or an explicit example object) into
// ordered key/value rows, with {{placeholders}} for undocumented fields.
func (b *oaBuilder) objectValues(schema *oaSchema, example any, examples map[string]oaExample) map[string]string {
	out := map[string]string{}
	if m, ok := example.(map[string]any); ok {
		for k, v := range m {
			out[k] = anyString(v)
		}
	}
	if len(out) == 0 && len(examples) > 0 {
		for _, k := range sortedKeys(examples) {
			if m, ok := examples[k].Value.(map[string]any); ok {
				for key, v := range m {
					out[key] = anyString(v)
				}
				break
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	if schema == nil {
		return out
	}
	s := schema
	if s.Ref != "" {
		s = b.schema(s.Ref)
	}
	for depth := 0; s != nil && depth < 8; depth++ {
		for _, k := range sortedKeys(s.Properties) {
			prop := s.Properties[k]
			if v, ok := b.explicitValue(&prop); ok {
				out[k] = anyString(v)
			} else if v := b.exampleFor(&prop, 1); v != nil {
				out[k] = anyString(v)
			} else {
				out[k] = "{{" + k + "}}"
			}
		}
		break
	}
	return out
}

// schema follows a $ref into components/schemas or Swagger definitions.
func (b *oaBuilder) schema(ref string) *oaSchema {
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	name := refTail(ref)
	if v, ok := b.doc.Components.Schemas[name]; ok {
		return &v
	}
	if v, ok := b.doc.Definitions[name]; ok {
		return &v
	}
	return nil
}

// exampleFor synthesizes a JSON value from a schema: explicit example or
// default first, then a shape the user can edit.
func (b *oaBuilder) exampleFor(s *oaSchema, depth int) any {
	if s == nil || depth > 8 {
		return nil
	}
	for d := 0; s.Ref != "" && d < 8; d++ {
		next := b.schema(s.Ref)
		if next == nil {
			break
		}
		s = next
	}
	if s.Example != nil {
		return s.Example
	}
	if s.Default != nil {
		return s.Default
	}
	if len(s.Enum) > 0 {
		return s.Enum[0]
	}
	switch s.Type {
	case "object":
		out := map[string]any{}
		for _, k := range sortedKeys(s.Properties) {
			prop := s.Properties[k]
			if v := b.exampleFor(&prop, depth+1); v != nil {
				out[k] = v
			}
		}
		return out
	case "array":
		if v := b.exampleFor(s.Items, depth+1); v != nil {
			return []any{v}
		}
		return []any{}
	case "integer", "number":
		return 0
	case "boolean":
		return false
	case "string":
		return oaStringSample(s.Format)
	}
	return nil
}

func oaStringSample(format string) string {
	switch strings.ToLower(format) {
	case "date-time":
		return "2024-01-01T00:00:00Z"
	case "date":
		return "2024-01-01"
	case "uuid":
		return "00000000-0000-0000-0000-000000000000"
	case "email":
		return "user@example.com"
	case "uri", "url":
		return "https://example.com"
	case "byte":
		return "c3RyaW5n"
	}
	return "string"
}

// authFor maps the operation's effective security requirement to our auth
// panel. The first supported scheme wins; unknown ones leave 无.
func (b *oaBuilder) authFor(op *oaOperation) authConfig {
	reqs := b.doc.Security
	if op.Security != nil {
		reqs = *op.Security
	}
	schemes := b.doc.Components.SecuritySchemes
	if len(schemes) == 0 {
		schemes = b.doc.SecurityDefinitions
	}
	for _, req := range reqs {
		for _, name := range sortedKeys(req) {
			if a := oaSchemeAuth(schemes[name]); a.Type != "" {
				return a
			}
		}
	}
	return authConfig{}
}

func oaSchemeAuth(s oaSecurityScheme) authConfig {
	switch strings.ToLower(s.Type) {
	case "basic":
		return authConfig{Type: "basic"}
	case "http":
		switch strings.ToLower(s.Scheme) {
		case "basic":
			return authConfig{Type: "basic"}
		case "bearer":
			return authConfig{Type: "bearer"}
		}
	case "apikey":
		if strings.EqualFold(s.In, "header") && s.Name != "" {
			return authConfig{Type: "apikey", Key: s.Name}
		}
	case "oauth2":
		return oaOAuthAuth(s)
	}
	return authConfig{}
}

// oaOAuthAuth maps OAuth 2 flows into the auth panel: the endpoint URLs and
// scope land in the fields; the client credentials stay for the user to fill.
func oaOAuthAuth(s oaSecurityScheme) authConfig {
	a := authConfig{Type: "oauth2"}
	use := func(grant, authURL, tokenURL string, scopes map[string]string) {
		a.OAuthGrant = grant
		a.OAuthAuthURL = authURL
		a.OAuthTokenURL = tokenURL
		a.OAuthScope = strings.Join(sortedKeys(scopes), " ")
	}
	switch {
	case s.Flows.ClientCredentials.TokenURL != "":
		use("client_credentials", "", s.Flows.ClientCredentials.TokenURL, s.Flows.ClientCredentials.Scopes)
	case s.Flows.Password.TokenURL != "":
		use("password", "", s.Flows.Password.TokenURL, s.Flows.Password.Scopes)
	case s.Flows.AuthorizationCode.AuthorizationURL != "" || s.Flows.AuthorizationCode.TokenURL != "":
		use("authorization_code", s.Flows.AuthorizationCode.AuthorizationURL, s.Flows.AuthorizationCode.TokenURL, s.Flows.AuthorizationCode.Scopes)
	case s.Flows.Implicit.AuthorizationURL != "":
		use("authorization_code", s.Flows.Implicit.AuthorizationURL, "", s.Flows.Implicit.Scopes)
	default: // Swagger 2
		switch strings.ToLower(s.Flow) {
		case "application":
			use("client_credentials", "", s.TokenURL, s.Scopes)
		case "password":
			use("password", "", s.TokenURL, s.Scopes)
		case "accesscode":
			use("authorization_code", s.AuthorizationURL, s.TokenURL, s.Scopes)
		case "implicit":
			use("authorization_code", s.AuthorizationURL, "", s.Scopes)
		}
	}
	return a
}

// oaConsumes reports whether the operation declares multipart form data.
func oaConsumes(docConsumes, opConsumes []string, multipartDefault bool) bool {
	list := opConsumes
	if len(list) == 0 {
		list = docConsumes
	}
	if len(list) == 0 {
		return multipartDefault
	}
	for _, c := range list {
		if strings.Contains(strings.ToLower(c), "multipart/form-data") {
			return true
		}
	}
	return false
}

// anyString renders a parameter/example value for the editor: strings stay
// verbatim, scalars print naturally, and structured values become JSON.
func anyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strings.TrimSuffix(fmt.Sprintf("%v", x), ".0")
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			parts = append(parts, anyString(item))
		}
		return strings.Join(parts, ",")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return anyString(v)
	}
	return string(b)
}

// oaDecode accepts JSON as-is and turns YAML into JSON so one typed struct
// serves both.
func oaDecode(data []byte) ([]byte, error) {
	t := bytes.TrimSpace(data)
	if len(t) == 0 {
		return nil, fmt.Errorf("文件为空")
	}
	if t[0] == '{' || t[0] == '[' {
		return data, nil
	}
	var v any
	if err := yaml.Unmarshal(t, &v); err != nil {
		return nil, fmt.Errorf("不是有效的 JSON 或 YAML: %w", err)
	}
	return json.Marshal(yamlJSONValue(v))
}

func yamlJSONValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			x[k] = yamlJSONValue(item)
		}
		return x
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[fmt.Sprint(k)] = yamlJSONValue(item)
		}
		return out
	case []any:
		for i := range x {
			x[i] = yamlJSONValue(x[i])
		}
		return x
	}
	return v
}

func refTail(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// sortedKeys is the deterministic order every map walk here uses, so an
// import produces the same entries on every machine.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
