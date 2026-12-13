package main

// postman_export.go writes the collection tree as a Postman Collection v2.1
// document, so a workspace can move into Postman (or come back through our
// importer). Auth, query rows, disabled headers and all body modes round-trip;
// declarative assertions stay in ApiTool because Postman's equivalent is a
// test script, not data.

import (
	"encoding/json"
	"net/url"
	"strings"
)

const pmCollectionSchema = "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"

type pmExportCollection struct {
	Info pmExportInfo   `json:"info"`
	Item []pmExportItem `json:"item"`
}

type pmExportInfo struct {
	Name   string `json:"name"`
	Schema string `json:"schema"`
}

type pmExportItem struct {
	Name    string           `json:"name"`
	Item    []pmExportItem   `json:"item,omitempty"`
	Request *pmExportRequest `json:"request,omitempty"`
	Auth    *pmAuth          `json:"auth,omitempty"` // folder-level auth
}

type pmExportRequest struct {
	Method string        `json:"method"`
	Header []pmKV        `json:"header,omitempty"`
	Body   *pmExportBody `json:"body,omitempty"`
	URL    pmExportURL   `json:"url"`
	Auth   *pmAuth       `json:"auth,omitempty"`
}

type pmExportURL struct {
	Raw   string `json:"raw"`
	Query []pmKV `json:"query,omitempty"`
}

type pmExportBody struct {
	Mode       string           `json:"mode"`
	Raw        string           `json:"raw,omitempty"`
	Options    *pmExportOptions `json:"options,omitempty"`
	GraphQL    *pmExportGraphQL `json:"graphql,omitempty"`
	Urlencoded []pmKV           `json:"urlencoded,omitempty"`
	Formdata   []pmExportForm   `json:"formdata,omitempty"`
}

type pmExportOptions struct {
	Raw pmExportLanguage `json:"raw"`
}

type pmExportLanguage struct {
	Language string `json:"language"`
}

type pmExportGraphQL struct {
	Query     string          `json:"query"`
	Variables json.RawMessage `json:"variables,omitempty"`
}

type pmExportForm struct {
	Key      string `json:"key"`
	Value    string `json:"value,omitempty"`
	Type     string `json:"type,omitempty"`
	Src      string `json:"src,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// buildPostmanCollection arranges the flat group paths into a folder tree and
// appends each group's requests. Empty folders survive the export.
func buildPostmanCollection(name string, groups []string, collections []savedRequest, groupAuth map[string]authConfig) pmExportCollection {
	root := newPMFolder("")
	for _, g := range groups {
		root.ensure(g)
	}
	for _, s := range collections {
		if s.Group != "" {
			root.ensure(s.Group)
		}
		root.requestsHolder(s.Group).requests = append(root.requestsHolder(s.Group).requests, s)
	}
	return pmExportCollection{
		Info: pmExportInfo{Name: name, Schema: pmCollectionSchema},
		Item: root.build(groupAuth),
	}
}

type pmExportFolder struct {
	name     string
	path     string // full folder path, for its auth entry
	order    []string
	children map[string]*pmExportFolder
	requests []savedRequest
}

func newPMFolder(name string) *pmExportFolder {
	return &pmExportFolder{name: name, children: map[string]*pmExportFolder{}}
}

func (f *pmExportFolder) ensure(path string) *pmExportFolder {
	node := f
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		next, ok := node.children[seg]
		if !ok {
			next = newPMFolder(seg)
			next.path = joinPath(node.path, seg)
			node.children[seg] = next
			node.order = append(node.order, seg)
		}
		node = next
	}
	return node
}

// requestsHolder places a request at the folder named by its group path.
func (f *pmExportFolder) requestsHolder(group string) *pmExportFolder {
	if strings.TrimSpace(group) == "" {
		return f
	}
	return f.ensure(group)
}

func (f *pmExportFolder) build(folderAuth map[string]authConfig) []pmExportItem {
	var items []pmExportItem
	for _, name := range f.order {
		child := f.children[name]
		item := pmExportItem{Name: name, Item: child.build(folderAuth)}
		if a, ok := folderAuth[child.path]; ok && a.Type != "" {
			item.Auth = pmAuthOf(a)
		}
		items = append(items, item)
	}
	for _, s := range f.requests {
		items = append(items, pmExportItem{Name: s.Name, Request: pmExportRequestOf(s)})
	}
	return items
}

func pmExportRequestOf(s savedRequest) *pmExportRequest {
	method := strings.TrimSpace(s.Method)
	if method == "" {
		method = "GET"
	}
	req := &pmExportRequest{
		Method: method,
		URL:    pmExportURLOf(s),
		Auth:   pmAuthOf(s.Auth),
	}
	for _, h := range s.Headers {
		req.Header = append(req.Header, pmKV{Key: h.Key, Value: h.Value, Disabled: h.Disabled})
	}
	req.Body = pmExportBodyOf(s)
	return req
}

// pmExportURLOf keeps the query rows and folds the enabled ones back into the
// raw URL, preserving {{variables}} verbatim (Postman reads them as variables).
func pmExportURLOf(s savedRequest) pmExportURL {
	u := pmExportURL{Raw: strings.TrimSpace(s.URL)}
	var pairs []string
	for _, p := range s.Params {
		if p.Key == "" {
			continue
		}
		u.Query = append(u.Query, pmKV{Key: p.Key, Value: p.Value, Disabled: p.Disabled})
		if p.Disabled {
			continue
		}
		pairs = append(pairs, pmEscape(p.Key)+"="+pmEscape(p.Value))
	}
	if len(pairs) > 0 {
		sep := "?"
		if strings.Contains(u.Raw, "?") {
			sep = "&"
		}
		u.Raw += sep + strings.Join(pairs, "&")
	}
	return u
}

// pmEscape percent-encodes one query component but leaves {{placeholders}}
// untouched, the spelling both ApiTool and Postman understand.
func pmEscape(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			b.WriteString(url.QueryEscape(s))
			return b.String()
		}
		j := strings.Index(s[i:], "}}")
		if j < 0 {
			b.WriteString(url.QueryEscape(s))
			return b.String()
		}
		b.WriteString(url.QueryEscape(s[:i]))
		b.WriteString(s[i : i+j+2])
		s = s[i+j+2:]
	}
}

func pmExportBodyOf(s savedRequest) *pmExportBody {
	switch s.BodyType {
	case "", "none":
		return nil
	case "json":
		return &pmExportBody{Mode: "raw", Raw: s.Body, Options: &pmExportOptions{Raw: pmExportLanguage{Language: "json"}}}
	case "text":
		return &pmExportBody{Mode: "raw", Raw: s.Body, Options: &pmExportOptions{Raw: pmExportLanguage{Language: "text"}}}
	case "form":
		b := &pmExportBody{Mode: "urlencoded"}
		for _, line := range strings.Split(s.Body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			b.Urlencoded = append(b.Urlencoded, pmKV{Key: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
		}
		return b
	case "form-data":
		b := &pmExportBody{Mode: "formdata"}
		for _, f := range s.FormFields {
			field := pmExportForm{Key: f.Key, Value: f.Value, Disabled: f.Disabled, Type: "text"}
			if f.IsFile {
				field.Type = "file"
				field.Src = f.FilePath
			}
			b.Formdata = append(b.Formdata, field)
		}
		return b
	case "graphql":
		b := &pmExportBody{Mode: "graphql", GraphQL: &pmExportGraphQL{Query: s.GqlQuery}}
		if v := strings.TrimSpace(s.GqlVars); v != "" && json.Valid([]byte(v)) {
			b.GraphQL.Variables = json.RawMessage(v)
		} else {
			b.GraphQL.Variables = json.RawMessage("{}")
		}
		return b
	}
	if s.Body != "" {
		return &pmExportBody{Mode: "raw", Raw: s.Body, Options: &pmExportOptions{Raw: pmExportLanguage{Language: "text"}}}
	}
	return nil
}

// pmAuthOf maps the auth panel to Postman's auth block, including OAuth 2 so
// the settings round-trip through our own importer.
func pmAuthOf(a authConfig) *pmAuth {
	switch a.Type {
	case "none":
		return &pmAuth{Type: "noauth"}
	case "basic":
		return &pmAuth{Type: "basic", Basic: []pmKV{
			{Key: "username", Value: a.Username, Type: "string"},
			{Key: "password", Value: a.Password, Type: "string"},
		}}
	case "bearer":
		return &pmAuth{Type: "bearer", Bearer: []pmKV{{Key: "token", Value: a.Token, Type: "string"}}}
	case "apikey":
		return &pmAuth{Type: "apikey", APIKey: []pmKV{
			{Key: "key", Value: a.Key, Type: "string"},
			{Key: "value", Value: a.Value, Type: "string"},
			{Key: "in", Value: "header", Type: "string"},
		}}
	case "oauth2":
		grant := normalizeOAuthGrant(a.OAuthGrant)
		return &pmAuth{Type: "oauth2", OAuth2: []pmKV{
			{Key: "grant_type", Value: grant, Type: "string"},
			{Key: "authUrl", Value: a.OAuthAuthURL, Type: "string"},
			{Key: "accessTokenUrl", Value: a.OAuthTokenURL, Type: "string"},
			{Key: "clientId", Value: a.OAuthClientID, Type: "string"},
			{Key: "clientSecret", Value: a.OAuthClientSecret, Type: "string"},
			{Key: "scope", Value: a.OAuthScope, Type: "string"},
			{Key: "username", Value: a.OAuthUser, Type: "string"},
			{Key: "password", Value: a.OAuthPass, Type: "string"},
			{Key: "addTokenTo", Value: "header", Type: "string"},
		}}
	}
	return nil
}

// exportPostmanJSON renders the whole workspace as a Postman v2.1 collection.
func (m *model) exportPostmanJSON() []byte {
	doc := buildPostmanCollection("ApiTool 集合", m.groupNames(), m.collections, m.groupAuth)
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil
	}
	return b
}
