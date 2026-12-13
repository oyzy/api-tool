package main

// har.go imports HTTP Archive (HAR) files, the JSON browsers and proxy tools
// export from their network panels. Each entry becomes a saved request; pages
// become folders, so a multi-site capture stays grouped.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type harFile struct {
	Log struct {
		Version string     `json:"version"`
		Pages   []harPage  `json:"pages"`
		Entries []harEntry `json:"entries"`
	} `json:"log"`
}

type harPage struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type harEntry struct {
	Pageref string     `json:"pageref"`
	Comment string     `json:"comment"`
	Request harRequest `json:"request"`
}

type harRequest struct {
	Method   string       `json:"method"`
	URL      string       `json:"url"`
	Headers  []harKV      `json:"headers"`
	PostData *harPostData `json:"postData"`
}

type harKV struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	FileName string `json:"fileName"` // multipart file part; the path itself does not survive
}

type harPostData struct {
	MimeType string  `json:"mimeType"`
	Text     string  `json:"text"`
	Params   []harKV `json:"params"`
}

// parseHARFile maps a HAR capture into the store's shapes. A page's title is
// the folder; entries outside any page land in the folder named after the file.
func parseHARFile(data []byte, fallbackName string) (importResult, error) {
	var f harFile
	if err := json.Unmarshal(data, &f); err != nil {
		return importResult{}, fmt.Errorf("不是有效的 HAR JSON: %w", err)
	}
	if len(f.Log.Entries) == 0 {
		return importResult{}, fmt.Errorf("HAR 里没有请求条目")
	}
	pageTitle := map[string]string{}
	for _, p := range f.Log.Pages {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = "未命名分组"
		}
		// a page title may carry a nested path from our own export; each
		// segment gets the same sanitization as a Postman folder
		pageTitle[p.ID] = oaGroupName(title)
	}
	fallback := sanitizePMGroup(strings.TrimSuffix(fallbackName, ".har"))
	var res importResult
	for _, e := range f.Log.Entries {
		req := e.Request
		if strings.TrimSpace(req.URL) == "" {
			continue
		}
		group := pageTitle[e.Pageref]
		if group == "" && e.Pageref == "" {
			group = fallback
		}
		s := savedRequest{
			Name:   harEntryName(e),
			Group:  group,
			Method: strings.ToUpper(strings.TrimSpace(req.Method)),
		}
		if s.Method == "" {
			s.Method = "GET"
		}
		s.URL, s.Params = splitURLQuery(req.URL)
		for _, h := range req.Headers {
			if skipHARHeader(h.Name) {
				continue
			}
			s.Headers = append(s.Headers, kv{Key: h.Name, Value: h.Value})
		}
		if p := req.PostData; p != nil {
			applyHARPostData(&s, p)
		}
		if group != "" && !containsString(res.groups, group) {
			res.groups = append(res.groups, group)
		}
		res.collections = append(res.collections, s)
	}
	if len(res.collections) == 0 {
		return importResult{}, fmt.Errorf("HAR 里没有可导入的请求")
	}
	return res, nil
}

// harEntryName labels a request by its comment, else METHOD + path. A distinct
// name per entry keeps a re-import matching the same saved request.
func harEntryName(e harEntry) string {
	if c := strings.TrimSpace(e.Comment); c != "" {
		return c
	}
	method := strings.ToUpper(strings.TrimSpace(e.Request.Method))
	if method == "" {
		method = "GET"
	}
	if u, err := url.Parse(e.Request.URL); err == nil && u.Path != "" && u.Path != "/" {
		return method + " " + u.Path
	}
	return method + " " + e.Request.URL
}

// skipHARHeader drops headers that are transport bookkeeping, not part of the
// user's request: HTTP/2 pseudo headers, Host, Content-Length and friends.
func skipHARHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "host", "content-length", "connection", "accept-encoding", "transfer-encoding":
		return true
	}
	return strings.HasPrefix(name, ":")
}

// applyHARPostData copies a capture's body into the editor's shape.
func applyHARPostData(s *savedRequest, p *harPostData) {
	mime := strings.ToLower(p.MimeType)
	switch {
	case strings.Contains(mime, "json"):
		s.BodyType = "json"
		s.Body = p.Text
	case strings.Contains(mime, "x-www-form-urlencoded"):
		s.BodyType = "form"
		var lines []string
		for _, kv := range p.Params {
			lines = append(lines, kv.Name+": "+kv.Value)
		}
		s.Body = strings.Join(lines, "\n")
	case strings.Contains(mime, "multipart/form-data"):
		s.BodyType = "form-data"
		for _, kv := range p.Params {
			if kv.Name == "" {
				continue
			}
			s.FormFields = append(s.FormFields, formField{Key: kv.Name, Value: kv.Value, IsFile: kv.FileName != ""})
		}
	case strings.TrimSpace(p.Text) != "":
		s.BodyType = "text"
		s.Body = p.Text
	default:
		return
	}
	if s.BodyType == "text" || s.BodyType == "json" {
		if s.Body == "" && len(p.Params) > 0 {
			// Some tools put a urlencoded body into params even without a
			// matching mime type; keep it visible rather than dropping it.
			var lines []string
			for _, kv := range p.Params {
				lines = append(lines, kv.Name+": "+kv.Value)
			}
			s.BodyType = "form"
			s.Body = strings.Join(lines, "\n")
		}
	}
	if s.BodyType == "json" && strings.TrimSpace(s.Body) == "" {
		s.BodyType = "none"
	}
}

// splitURLQuery turns a full URL into our URL field (without its query) and
// ordered parameter rows, unescaping both halves like the cURL importer.
func splitURLQuery(raw string) (string, []kv) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return raw, nil
	}
	clean := u.Scheme + "://" + u.Host + u.Path
	var params []kv
	for _, pair := range strings.Split(u.RawQuery, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		key, kerr := url.QueryUnescape(k)
		val, verr := url.QueryUnescape(v)
		if kerr != nil || verr != nil {
			key, val = k, v
		}
		params = append(params, kv{Key: key, Value: val})
	}
	return clean, params
}
