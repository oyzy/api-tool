package main

// openapi_export.go writes the workspace as an OpenAPI 3.0 document. The
// importer's x-apitool-group extension keeps nested folders exact, while the
// standard tags/parameters/requestBody/security fields keep the document
// useful to other tools.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"gopkg.in/yaml.v3"
)

// oaExportSchemes registers distinct security definitions while walking the
// collections: basic/bearer/api-key definitions by kind, OAuth2 by endpoints
// and grant. Requests sharing a definition share its name.
type oaExportSchemes struct {
	defs  map[string]any
	names map[string]string
}

func newOAExportSchemes() *oaExportSchemes {
	return &oaExportSchemes{defs: map[string]any{}, names: map[string]string{}}
}

func (e *oaExportSchemes) scheme(a authConfig) (string, []string) {
	if a.Type == "" || a.Type == "none" {
		return "", nil
	}
	key := a.Type + "|" + strings.ToLower(strings.TrimSpace(a.Key)) + "|" +
		strings.TrimSpace(a.OAuthTokenURL) + "|" + strings.TrimSpace(a.OAuthAuthURL) + "|" +
		normalizeOAuthGrant(a.OAuthGrant)
	if name, ok := e.names[key]; ok {
		if a.Type == "oauth2" {
			e.mergeScopes(name, a.OAuthGrant, a.OAuthScope)
			return name, oaScopeList(a.OAuthScope)
		}
		return name, []string{}
	}
	var def map[string]any
	var base string
	switch a.Type {
	case "basic":
		base = "basicAuth"
		def = map[string]any{"type": "http", "scheme": "basic"}
	case "bearer":
		base = "bearerAuth"
		def = map[string]any{"type": "http", "scheme": "bearer"}
	case "apikey":
		base = "apiKeyAuth"
		def = map[string]any{"type": "apiKey", "in": "header", "name": oaAPIKeyHeader(a.Key)}
	case "oauth2":
		base = "oauth2"
		def = map[string]any{"type": "oauth2", "flows": oaExportFlows(a)}
	default:
		return "", nil
	}
	name := e.uniqueName(base)
	e.names[key] = name
	e.defs[name] = def
	if a.Type == "oauth2" {
		return name, oaScopeList(a.OAuthScope)
	}
	return name, []string{}
}

func (e *oaExportSchemes) uniqueName(base string) string {
	if _, taken := e.defs[base]; !taken {
		return base
	}
	for i := 2; ; i++ {
		name := fmt.Sprintf("%s%d", base, i)
		if _, taken := e.defs[name]; !taken {
			return name
		}
	}
}

// mergeScopes adds a later request's OAuth scopes to the shared definition,
// so a scope used by any request is declared in the scheme.
func (e *oaExportSchemes) mergeScopes(name, grant, scope string) {
	scopes := oaScopeList(scope)
	if len(scopes) == 0 {
		return
	}
	def, ok := e.defs[name].(map[string]any)
	if !ok {
		return
	}
	flows, ok := def["flows"].(map[string]any)
	if !ok {
		return
	}
	flowKey := oaFlowKey(grant)
	flow, ok := flows[flowKey].(map[string]any)
	if !ok {
		return
	}
	existing, ok := flow["scopes"].(map[string]any)
	if !ok {
		existing = map[string]any{}
		flow["scopes"] = existing
	}
	for _, s := range scopes {
		if _, ok := existing[s]; !ok {
			existing[s] = ""
		}
	}
}

func oaFlowKey(grant string) string {
	switch normalizeOAuthGrant(grant) {
	case "password":
		return "password"
	case "authorization_code":
		return "authorizationCode"
	}
	return "clientCredentials"
}

func oaExportFlows(a authConfig) map[string]any {
	scopes := map[string]any{}
	for _, s := range oaScopeList(a.OAuthScope) {
		scopes[s] = ""
	}
	flow := map[string]any{"tokenUrl": a.OAuthTokenURL, "scopes": scopes}
	switch normalizeOAuthGrant(a.OAuthGrant) {
	case "password":
		return map[string]any{"password": flow}
	case "authorization_code":
		flow["authorizationUrl"] = a.OAuthAuthURL
		return map[string]any{"authorizationCode": flow}
	}
	return map[string]any{"clientCredentials": flow}
}

// oaScopeList splits the auth panel's space-separated scope field.
func oaScopeList(scope string) []string {
	out := []string{}
	for _, s := range strings.Fields(scope) {
		if !containsString(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func oaAPIKeyHeader(key string) string {
	if strings.TrimSpace(key) == "" {
		return "X-API-Key"
	}
	return key
}

// buildOpenAPIDoc maps every saved request into a path operation. Query and
// header rows become parameters, bodies become requestBody content, and each
// request's effective auth becomes a security requirement and a component.
func (m *model) buildOpenAPIDoc() map[string]any {
	paths := map[string]any{}
	schemes := newOAExportSchemes()
	var servers []string
	seenOrigin := map[string]bool{}
	opIDs := map[string]int{}

	for _, s := range m.collections {
		origin, path, query := oaExportURLParts(s)
		if origin != "" && !seenOrigin[origin] {
			seenOrigin[origin] = true
			servers = append(servers, origin)
		}
		path = oaExportPath(path)
		method := strings.ToLower(strings.TrimSpace(s.Method))
		if method == "" {
			method = "get"
		}
		item, ok := paths[path].(map[string]any)
		if !ok {
			item = map[string]any{}
			paths[path] = item
		}

		name := strings.TrimSpace(s.Name)
		if name == "" {
			name = strings.ToUpper(method) + " " + path
		}
		op := map[string]any{
			"summary":   name,
			"responses": map[string]any{"200": map[string]any{"description": "成功"}},
		}
		baseID := oaOperationID(method, path)
		opIDs[baseID]++
		if n := opIDs[baseID]; n > 1 {
			baseID = fmt.Sprintf("%s_%d", baseID, n)
		}
		op["operationId"] = baseID
		if s.Group != "" {
			top := strings.Split(s.Group, "/")[0]
			op["tags"] = []any{top}
			op["x-apitool-group"] = s.Group
		}
		if params := oaExportParameters(path, query, s.Headers); len(params) > 0 {
			op["parameters"] = params
		}
		if body := oaExportBody(s); body != nil {
			op["requestBody"] = body
		}
		if scheme, scopes := schemes.scheme(m.requestAuth(s.Auth, s.Group)); scheme != "" {
			req := map[string][]string{scheme: scopes}
			op["security"] = []any{req}
		}
		item[method] = op
	}

	doc := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":   "ApiTool 集合",
			"version": "1.0.0",
		},
		"paths": paths,
	}
	if len(servers) > 0 {
		list := make([]any, 0, len(servers))
		for _, origin := range servers {
			list = append(list, map[string]any{"url": origin})
		}
		doc["servers"] = list
	}
	if len(schemes.defs) > 0 {
		doc["components"] = map[string]any{"securitySchemes": schemes.defs}
	}
	return doc
}

// oaExportURLParts separates the server origin from the path and collects the
// query rows. It works on the raw string rather than url.Parse so a {{base}}
// or https://{{host}} placeholder survives as the server URL.
func oaExportURLParts(s savedRequest) (origin, path string, query []kv) {
	raw := strings.TrimSpace(s.URL)
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		query = oaExportQuery(raw[i+1:])
		raw = raw[:i]
	}
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	switch {
	case strings.HasPrefix(raw, "{{"):
		// a variable-only base: keep it as the server and the rest as path
		if end := strings.Index(raw, "}}"); end >= 0 {
			origin = raw[:end+2]
			path = raw[end+2:]
		} else {
			path = raw
		}
	default:
		if i := strings.Index(raw, "://"); i > 0 {
			scheme := raw[:i]
			rest := raw[i+3:]
			if j := strings.IndexByte(rest, '/'); j >= 0 {
				origin = scheme + "://" + rest[:j]
				path = rest[j:]
			} else {
				origin = raw
				path = "/"
			}
		} else {
			path = raw
		}
	}
	query = append(query, s.Params...)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return origin, path, query
}

// oaExportQuery decodes one query string, placeholders included.
func oaExportQuery(raw string) []kv {
	var out []kv
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		key, kerr := url.QueryUnescape(k)
		val, verr := url.QueryUnescape(v)
		if kerr != nil || verr != nil {
			key, val = k, v
		}
		out = append(out, kv{Key: key, Value: val})
	}
	return out
}

// oaExportPath turns the editor's {{var}} placeholders into OpenAPI's {var}.
func oaExportPath(path string) string {
	path = strings.ReplaceAll(path, "{{", "{")
	path = strings.ReplaceAll(path, "}}", "}")
	return path
}

func oaExportParameters(path string, query []kv, headers []kv) []any {
	var params []any
	seen := map[string]bool{}
	for _, match := range oaPathVar.FindAllStringSubmatch(path, -1) {
		name := match[1]
		key := "path:" + name
		if seen[key] {
			continue
		}
		seen[key] = true
		params = append(params, map[string]any{
			"name": name, "in": "path", "required": true,
			"schema": map[string]any{"type": "string"},
		})
	}
	for _, q := range query {
		if q.Key == "" || q.Disabled {
			continue
		}
		key := "query:" + q.Key
		if seen[key] {
			continue
		}
		seen[key] = true
		p := map[string]any{
			"name": q.Key, "in": "query",
			"schema": map[string]any{"type": "string"},
		}
		if q.Value != "" {
			p["example"] = q.Value
		}
		params = append(params, p)
	}
	for _, h := range headers {
		if h.Key == "" || h.Disabled || oaSkipExportHeader(h.Key) {
			continue
		}
		key := "header:" + strings.ToLower(h.Key)
		if seen[key] {
			continue
		}
		seen[key] = true
		p := map[string]any{
			"name": h.Key, "in": "header",
			"schema": map[string]any{"type": "string"},
		}
		if h.Value != "" {
			p["example"] = h.Value
		}
		params = append(params, p)
	}
	return params
}

// oaSkipExportHeader keeps the headers the body and auth panel already model
// out of the parameter list.
func oaSkipExportHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "content-type", "content-length", "host", "connection", "accept-encoding":
		return true
	}
	return false
}

func oaExportBody(s savedRequest) map[string]any {
	body := strings.TrimSpace(s.Body)
	switch s.BodyType {
	case "json":
		if body == "" {
			return nil
		}
		media := map[string]any{}
		if v, ok := oaJSONValue(body); ok {
			media["example"] = v
		} else {
			media["example"] = s.Body
		}
		return map[string]any{
			"required": true,
			"content":  map[string]any{"application/json": media},
		}
	case "text":
		if body == "" {
			return nil
		}
		return map[string]any{
			"required": true,
			"content":  map[string]any{"text/plain": map[string]any{"example": s.Body}},
		}
	case "form":
		fields := parseBulkLines(s.Body)
		if len(fields) == 0 {
			return nil
		}
		props := map[string]any{}
		example := map[string]any{}
		for _, f := range fields {
			if f.Key == "" {
				continue
			}
			props[f.Key] = map[string]any{"type": "string"}
			example[f.Key] = f.Value
		}
		return map[string]any{
			"required": true,
			"content": map[string]any{"application/x-www-form-urlencoded": map[string]any{
				"schema":  map[string]any{"type": "object", "properties": props},
				"example": example,
			}},
		}
	case "form-data":
		props := map[string]any{}
		for _, f := range s.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			prop := map[string]any{"type": "string"}
			if f.IsFile {
				prop["format"] = "binary"
			} else if f.Value != "" {
				prop["example"] = f.Value
			}
			props[f.Key] = prop
		}
		if len(props) == 0 {
			return nil
		}
		return map[string]any{
			"required": true,
			"content": map[string]any{"multipart/form-data": map[string]any{
				"schema": map[string]any{"type": "object", "properties": props},
			}},
		}
	case "graphql":
		if strings.TrimSpace(s.GqlQuery) == "" {
			return nil
		}
		wire := composeGraphQL(s.GqlQuery, s.GqlVars)
		media := map[string]any{}
		if v, ok := oaJSONValue(wire); ok {
			media["example"] = v
		} else {
			media["example"] = wire
		}
		return map[string]any{
			"required": true,
			"content":  map[string]any{"application/json": media},
		}
	}
	return nil
}

func oaJSONValue(body string) (any, bool) {
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return nil, false
	}
	return v, true
}

// oaOperationID keeps IDs stable and readable without letting punctuation or
// placeholders break them.
func oaOperationID(method, path string) string {
	var b strings.Builder
	b.WriteString(method)
	for _, r := range path {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '/' || r == '_' || r == '-' || r == '{' || r == '}':
			b.WriteRune('_')
		}
	}
	id := strings.Trim(b.String(), "_")
	if id == "" {
		return method + "_root"
	}
	return id
}

// exportOpenAPIToFile renders and saves the document. The chosen extension
// decides the format, so either menu entry can produce JSON or YAML.
func (m *model) exportOpenAPIToFile(wantYAML bool) {
	name := "apitool-openapi.json"
	ext := ".json"
	if wantYAML {
		name = "apitool-openapi.yaml"
		ext = ".yaml"
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "导出 OpenAPI 3",
		SuggestedName:    name,
		DefaultExtension: ext,
	})
	if err != nil {
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if path == "" {
		return
	}
	yamlFormat := wantYAML
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		yamlFormat = true
	case ".json":
		yamlFormat = false
	}
	doc := m.buildOpenAPIDoc()
	var body []byte
	if yamlFormat {
		body, err = yaml.Marshal(doc)
		if err == nil {
			body = append([]byte("# Generated by ApiTool\n"), body...)
		}
	} else {
		body, err = json.MarshalIndent(doc, "", "  ")
	}
	if err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已导出", "OpenAPI 3 规范已写入 "+path, ui.ToastSuccess)
}
