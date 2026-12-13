package main

// postman.go imports Postman's own export formats so users arrive with their
// existing work: collection exports (v2.x, folders nest via item[]) and
// environment exports (a name plus a values list). Both are detected from the
// JSON shape, so one menu item serves either.
import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// pmFile is the union of both export shapes: a collection has info+item, an
// environment has name+values.
type pmFile struct {
	Info struct {
		Name string `json:"name"`
	} `json:"info"`
	Name     string   `json:"name"` // environment exports
	Auth     *pmAuth  `json:"auth"` // collection-level auth, inherited by requests
	Item     []pmItem `json:"item"`
	Variable []pmKV   `json:"variable"`
	Values   []pmKV   `json:"values"`
}

// pmAuth is Postman's auth block; params are key/value pairs named after the
// auth type (bearer → token, basic → username/password, apikey → key/value/in).
type pmAuth struct {
	Type   string `json:"type"`
	Bearer []pmKV `json:"bearer,omitempty"`
	Basic  []pmKV `json:"basic,omitempty"`
	APIKey []pmKV `json:"apikey,omitempty"`
	OAuth2 []pmKV `json:"oauth2,omitempty"`
}

// valueOf picks one param's value by key.
func (a *pmAuth) valueOf(key string) string {
	for _, list := range [][]pmKV{a.Bearer, a.Basic, a.APIKey, a.OAuth2} {
		for _, kv := range list {
			if kv.Key == key {
				return kv.Value
			}
		}
	}
	return ""
}

type pmItem struct {
	Name    string     `json:"name"`
	Item    []pmItem   `json:"item"`    // a folder's children
	Request *pmRequest `json:"request"` // nil for folders
	Auth    *pmAuth    `json:"auth"`    // folder-level auth, inherited by its requests
}

type pmRequest struct {
	Method string          `json:"method"`
	URL    json.RawMessage `json:"url"` // a string or a {raw, query} object
	Header []pmKV          `json:"header"`
	Body   *pmBody         `json:"body"`
	Auth   *pmAuth         `json:"auth"` // request-level auth overrides the collection's
}

type pmBody struct {
	Mode     string `json:"mode"`
	Raw      string `json:"raw"`
	Language string `json:"language"`
	Options  struct {
		Raw struct {
			Language string `json:"language"`
		} `json:"raw"`
	} `json:"options"`
	GraphQL *struct {
		Query     string          `json:"query"`
		Variables json.RawMessage `json:"variables"`
	} `json:"graphql"`
	Formdata   []pmKV `json:"formdata"`
	Urlencoded []pmKV `json:"urlencoded"`
}

type pmKV struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"` // environment exports carry enabled, headers carry disabled
}

// pmEnvValue is one value of a Postman environment export: the shape our
// environment export writes and the import reads back.
type pmEnvValue struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Enabled bool   `json:"enabled"`
}

// importResult is one parsed export: everything the store needs to absorb it.
type importResult struct {
	collections []savedRequest
	groups      []string
	groupAuth   map[string]authConfig // folder auth imported from Postman folders
	envSets     []envSet
}

// absorb merges a parsed file into the combined import, deduplicating folders
// and letting a later file's folder auth win.
func (r *importResult) absorb(part importResult) {
	r.collections = append(r.collections, part.collections...)
	for _, g := range part.groups {
		if !containsString(r.groups, g) {
			r.groups = append(r.groups, g)
		}
	}
	for g, a := range part.groupAuth {
		if r.groupAuth == nil {
			r.groupAuth = map[string]authConfig{}
		}
		r.groupAuth[g] = a
	}
	r.envSets = append(r.envSets, part.envSets...)
}

// parsePostmanFile detects the export kind and maps it into the store's
// shapes. Folder names cannot carry our "/" path separator, so they are
// flattened to "-".
func parsePostmanFile(data []byte, fallbackName string) (importResult, error) {
	var f pmFile
	if err := json.Unmarshal(data, &f); err != nil {
		return importResult{}, fmt.Errorf("不是有效的 JSON: %w", err)
	}
	var res importResult
	switch {
	case len(f.Item) > 0 || f.Info.Name != "":
		// a collection export
		name := f.Info.Name
		if name == "" {
			name = fallbackName
		}
		walkPMItemsAuth(f.Item, "", f.Auth, false, &res)
		if len(f.Variable) > 0 {
			res.envSets = append(res.envSets, envSet{Name: name, Vars: pmVarsToKV(f.Variable)})
		}
	case len(f.Values) > 0:
		// an environment export
		envName := f.Name
		if envName == "" {
			envName = fallbackName
		}
		res.envSets = append(res.envSets, envSet{Name: envName, Vars: pmVarsToKV(f.Values)})
	default:
		return importResult{}, fmt.Errorf("无法识别的 Postman 文件（既不是集合也不是环境）")
	}
	return res, nil
}

// walkPMItems maps Postman items: requests become collection entries, folders
// become nested group paths.
func walkPMItems(items []pmItem, group string, res *importResult) {
	walkPMItemsAuth(items, group, nil, false, res)
}

// walkPMItemsAuth carries auth down Postman's tree: collection-level auth is
// copied into each request (as before), while folder-level auth is stored on
// the folder and left to our own inheritance, so editing the folder still
// reaches its members. Request-level noauth becomes our "none" stop.
func walkPMItemsAuth(items []pmItem, group string, inherited *pmAuth, folderAuth bool, res *importResult) {
	for _, it := range items {
		if it.Request == nil { // a folder
			folder := sanitizePMGroup(it.Name)
			path := folder
			if group != "" {
				path = group + "/" + folder
			}
			if !containsString(res.groups, path) {
				res.groups = append(res.groups, path)
			}
			nextFolderAuth := folderAuth
			if it.Auth != nil {
				nextFolderAuth = true
				if a := pmAuthToConfig(it.Auth); a.Type != "" {
					if res.groupAuth == nil {
						res.groupAuth = map[string]authConfig{}
					}
					res.groupAuth[path] = a
				}
			}
			walkPMItemsAuth(it.Item, path, inherited, nextFolderAuth, res)
			continue
		}
		req := it.Request
		var auth authConfig
		switch {
		case req.Auth != nil:
			auth = pmAuthToConfig(req.Auth)
		case folderAuth:
			// empty: the folder's auth applies at send time
		default:
			auth = pmAuthToConfig(inherited)
		}
		s := savedRequest{
			Name:   it.Name,
			Group:  group,
			Method: req.Method,
			Auth:   auth,
		}
		if s.Method == "" {
			s.Method = "GET"
		}
		s.URL, s.Params = pmURLParts(req.URL)
		for _, h := range req.Header {
			s.Headers = append(s.Headers, kv{Key: h.Key, Value: h.Value, Disabled: h.Disabled})
		}
		if b := req.Body; b != nil {
			switch b.Mode {
			case "raw":
				s.Body = b.Raw
				s.BodyType = "text"
				lang := strings.ToLower(b.Options.Raw.Language)
				if lang == "" {
					lang = strings.ToLower(b.Language)
				}
				if strings.Contains(lang, "json") {
					s.BodyType = "json"
				}
			case "formdata":
				s.BodyType = "form-data"
				for _, f := range b.Formdata {
					if f.Type == "file" {
						continue // no local path survives an export
					}
					s.FormFields = append(s.FormFields, formField{Key: f.Key, Value: f.Value, Disabled: f.Disabled})
				}
			case "urlencoded":
				s.BodyType = "form"
				for _, f := range b.Urlencoded {
					if f.Disabled {
						continue
					}
					s.Body += f.Key + ": " + f.Value + "\n"
				}
			case "graphql":
				if b.GraphQL != nil && b.GraphQL.Query != "" {
					s.BodyType = "graphql"
					s.GqlQuery = b.GraphQL.Query
					if len(b.GraphQL.Variables) > 0 {
						s.GqlVars = string(b.GraphQL.Variables)
					}
				}
			}
		}
		res.collections = append(res.collections, s)
	}
}

// pmAuthToConfig maps Postman's auth block into our auth panel's config. Only
// the three kinds we support are mapped; everything else imports as 无.
func pmAuthToConfig(a *pmAuth) authConfig {
	if a == nil {
		return authConfig{}
	}
	switch strings.ToLower(a.Type) {
	case "noauth":
		return authConfig{Type: "none"}
	case "bearer":
		return authConfig{Type: "bearer", Token: a.valueOf("token")}
	case "basic":
		return authConfig{Type: "basic", Username: a.valueOf("username"), Password: a.valueOf("password")}
	case "apikey":
		if strings.EqualFold(a.valueOf("in"), "query") {
			return authConfig{} // our apikey lives in a header only
		}
		return authConfig{Type: "apikey", Key: a.valueOf("key"), Value: a.valueOf("value")}
	case "oauth2":
		grant := strings.ToLower(strings.TrimSpace(a.valueOf("grant_type")))
		if grant == "implicit" {
			grant = "authorization_code"
		}
		return authConfig{
			Type:              "oauth2",
			OAuthGrant:        grant,
			OAuthAuthURL:      a.valueOf("authUrl"),
			OAuthTokenURL:     a.valueOf("accessTokenUrl"),
			OAuthClientID:     a.valueOf("clientId"),
			OAuthClientSecret: a.valueOf("clientSecret"),
			OAuthScope:        a.valueOf("scope"),
			OAuthUser:         a.valueOf("username"),
			OAuthPass:         a.valueOf("password"),
		}
	}
	// A declared kind we cannot send (digest, hawk, …) must not silently fall
	// back to an inherited one: it becomes an explicit no-auth stop.
	if strings.TrimSpace(a.Type) != "" {
		return authConfig{Type: "none"}
	}
	return authConfig{}
}

// pmURLParts splits a Postman URL (a raw string or an object) into our shape:
// a clean URL plus its query as ordered params.
func pmURLParts(raw json.RawMessage) (string, []kv) {
	if len(raw) == 0 {
		return "", nil
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString, nil
	}
	var obj struct {
		Raw   string `json:"raw"`
		Query []pmKV `json:"query"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj.Raw == "" {
		return strings.TrimSpace(string(raw)), nil
	}
	clean := obj.Raw
	if u, err := url.Parse(obj.Raw); err == nil && u.RawQuery != "" {
		clean = u.Scheme + "://" + u.Host + u.Path
	}
	// An object URL carries its query rows, including disabled ones; prefer
	// them to re-parsing the raw string, which only ever holds enabled pairs.
	if len(obj.Query) > 0 {
		var params []kv
		for _, q := range obj.Query {
			if q.Key == "" {
				continue
			}
			params = append(params, kv{Key: q.Key, Value: q.Value, Disabled: q.Disabled})
		}
		return clean, params
	}
	var params []kv
	if u, err := url.Parse(obj.Raw); err == nil && u.RawQuery != "" {
		for _, pair := range strings.Split(u.RawQuery, "&") {
			k, v, _ := strings.Cut(pair, "=")
			if k == "" {
				continue
			}
			key, kerr := url.QueryUnescape(k)
			val, verr := url.QueryUnescape(v)
			if kerr != nil || verr != nil {
				key, val = k, v
			}
			params = append(params, kv{Key: key, Value: val})
		}
	}
	return clean, params
}

// pmVarsToKV maps Postman variables/environments into our kv rows, keeping
// the disabled flag. Environment exports say enabled (absent = on), headers
// say disabled, so both spellings land correctly.
func pmVarsToKV(vars []pmKV) []kv {
	var out []kv
	for _, v := range vars {
		if v.Key == "" {
			continue
		}
		disabled := v.Disabled
		if v.Enabled != nil {
			disabled = !*v.Enabled
		}
		out = append(out, kv{Key: v.Key, Value: v.Value, Disabled: disabled})
	}
	return out
}

// sanitizePMGroup keeps our group path model intact: folder names from
// Postman may carry "/".
func sanitizePMGroup(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "未命名分组"
	}
	return strings.ReplaceAll(name, "/", "-")
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
