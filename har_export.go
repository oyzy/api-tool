package main

// har_export.go writes saved requests as an HTTP Archive (HAR 1.2) document.
// The importer reads the same shape, so a collection can leave for a proxy or
// browser devtools and come back without losing the folder tree.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

type harExportFile struct {
	Log harExportLog `json:"log"`
}

type harExportLog struct {
	Version string           `json:"version"`
	Creator harExportCreator `json:"creator"`
	Pages   []harExportPage  `json:"pages,omitempty"`
	Entries []harExportEntry `json:"entries"`
}

type harExportCreator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type harExportPage struct {
	StartedDateTime string         `json:"startedDateTime"`
	ID              string         `json:"id"`
	Title           string         `json:"title"`
	PageTimings     harExportTimes `json:"pageTimings"`
}

type harExportTimes struct {
	OnContentLoad int `json:"onContentLoad"`
	OnLoad        int `json:"onLoad"`
}

type harExportEntry struct {
	StartedDateTime string             `json:"startedDateTime"`
	Time            int                `json:"time"`
	Request         harExportRequest   `json:"request"`
	Response        harExportResponse  `json:"response"`
	Cache           map[string]any     `json:"cache"`
	Timings         harExportEntryTime `json:"timings"`
	Comment         string             `json:"comment,omitempty"`
	PageRef         string             `json:"pageref,omitempty"`
}

type harExportEntryTime struct {
	Send    int `json:"send"`
	Wait    int `json:"wait"`
	Receive int `json:"receive"`
}

type harExportRequest struct {
	Method      string             `json:"method"`
	URL         string             `json:"url"`
	HTTPVersion string             `json:"httpVersion"`
	Cookies     []any              `json:"cookies"`
	Headers     []harExportKV      `json:"headers"`
	QueryString []harExportKV      `json:"queryString"`
	HeadersSize int                `json:"headersSize"`
	BodySize    int                `json:"bodySize"`
	PostData    *harExportPostData `json:"postData,omitempty"`
}

type harExportKV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harExportPostData struct {
	MimeType string           `json:"mimeType"`
	Text     string           `json:"text,omitempty"`
	Params   []harExportParam `json:"params,omitempty"`
}

type harExportParam struct {
	Name        string `json:"name"`
	Value       string `json:"value,omitempty"`
	FileName    string `json:"fileName,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

type harExportResponse struct {
	Status      int           `json:"status"`
	StatusText  string        `json:"statusText"`
	HTTPVersion string        `json:"httpVersion"`
	Cookies     []any         `json:"cookies"`
	Headers     []harExportKV `json:"headers"`
	Content     struct {
		Size     int    `json:"size"`
		MimeType string `json:"mimeType"`
	} `json:"content"`
	RedirectURL string `json:"redirectURL"`
	HeadersSize int    `json:"headersSize"`
	BodySize    int    `json:"bodySize"`
}

// buildHARExport maps the collection tree into pages (the folders) and entries.
func (m *model) buildHARExport() harExportFile {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	pageID := map[string]string{}
	var pages []harExportPage
	for _, s := range m.collections {
		if s.Group == "" {
			continue
		}
		if _, ok := pageID[s.Group]; ok {
			continue
		}
		id := fmt.Sprintf("page_%d", len(pages)+1)
		pageID[s.Group] = id
		pages = append(pages, harExportPage{
			StartedDateTime: now,
			ID:              id,
			Title:           s.Group,
			PageTimings:     harExportTimes{OnContentLoad: -1, OnLoad: -1},
		})
	}

	entries := make([]harExportEntry, 0, len(m.collections))
	for _, s := range m.collections {
		entries = append(entries, harExportEntryOf(m, s, now, pageID[s.Group]))
	}
	return harExportFile{Log: harExportLog{
		Version: "1.2",
		Creator: harExportCreator{Name: "ApiTool", Version: appVersion},
		Pages:   pages,
		Entries: entries,
	}}
}

func harExportEntryOf(m *model, s savedRequest, now, pageRef string) harExportEntry {
	method := strings.TrimSpace(s.Method)
	if method == "" {
		method = "GET"
	}
	rawURL := pmExportURLOf(s).Raw
	entry := harExportEntry{
		StartedDateTime: now,
		Request: harExportRequest{
			Method:      method,
			URL:         rawURL,
			HTTPVersion: "HTTP/1.1",
			Cookies:     []any{},
			Headers:     m.harExportHeaders(s),
			QueryString: harQueryRows(rawURL),
			HeadersSize: -1,
		},
		Response: harExportResponse{
			Status:      0,
			StatusText:  "",
			HTTPVersion: "HTTP/1.1",
			Cookies:     []any{},
			Headers:     []harExportKV{},
			RedirectURL: "",
			HeadersSize: -1,
			BodySize:    -1,
		},
		Cache:   map[string]any{},
		Timings: harExportEntryTime{},
		Comment: s.Name,
		PageRef: pageRef,
	}
	if body := harPostDataOf(s); body != nil {
		entry.Request.PostData = body
		entry.Request.BodySize = len(body.Text)
	}
	return entry
}

// harExportHeaders carries the auth the request would send, then the user's
// enabled rows (which win on the same name), plus the body's content type.
func (m *model) harExportHeaders(s savedRequest) []harExportKV {
	var out []harExportKV
	index := map[string]int{}
	add := func(name, value string) {
		if name == "" {
			return
		}
		key := strings.ToLower(name)
		if i, ok := index[key]; ok {
			out[i].Value = value
			return
		}
		index[key] = len(out)
		out = append(out, harExportKV{Name: name, Value: value})
	}
	for _, h := range authHeaders(m.requestAuth(s.Auth, s.Group), nil) {
		add(h.Key, h.Value)
	}
	for _, h := range s.Headers {
		if !h.Disabled {
			add(h.Key, h.Value)
		}
	}
	switch s.BodyType {
	case "json", "graphql":
		add("Content-Type", "application/json")
	case "form":
		add("Content-Type", "application/x-www-form-urlencoded")
	case "text":
		add("Content-Type", "text/plain")
	}
	return out
}

func harPostDataOf(s savedRequest) *harExportPostData {
	switch s.BodyType {
	case "json":
		if s.Body == "" {
			return nil
		}
		return &harExportPostData{MimeType: "application/json", Text: s.Body}
	case "text":
		if s.Body == "" {
			return nil
		}
		return &harExportPostData{MimeType: "text/plain", Text: s.Body}
	case "form":
		fields := parseBulkLines(s.Body)
		if len(fields) == 0 {
			return nil
		}
		body := &harExportPostData{MimeType: "application/x-www-form-urlencoded", Text: s.Body}
		for _, f := range fields {
			body.Params = append(body.Params, harExportParam{Name: f.Key, Value: f.Value})
		}
		return body
	case "form-data":
		body := &harExportPostData{MimeType: "multipart/form-data"}
		for _, f := range s.FormFields {
			if f.Disabled || f.Key == "" {
				continue
			}
			p := harExportParam{Name: f.Key, Value: f.Value}
			if f.IsFile {
				p.Value = ""
				p.FileName = baseName(f.FilePath)
				p.ContentType = "application/octet-stream"
			}
			body.Params = append(body.Params, p)
		}
		if len(body.Params) == 0 {
			return nil
		}
		return body
	case "graphql":
		if strings.TrimSpace(s.GqlQuery) == "" {
			return nil
		}
		return &harExportPostData{MimeType: "application/json", Text: composeGraphQL(s.GqlQuery, s.GqlVars)}
	}
	return nil
}

// harQueryRows decodes the raw URL's query into HAR's name/value list.
func harQueryRows(raw string) []harExportKV {
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery == "" {
		return nil
	}
	var rows []harExportKV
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
		rows = append(rows, harExportKV{Name: key, Value: val})
	}
	return rows
}

// exportHARToFile renders and saves the capture.
func (m *model) exportHARToFile() {
	doc := m.buildHARExport()
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	path, err := app.SaveFile(app.SaveFileOptions{
		Title:            "导出 HAR 抓包",
		SuggestedName:    "apitool-capture.har",
		DefaultExtension: ".har",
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
	if err := os.WriteFile(path, body, 0o644); err != nil {
		m.toaster.Show("导出失败", err.Error(), ui.ToastError)
		return
	}
	m.toaster.Show("已导出", "HAR 抓包已写入 "+path, ui.ToastSuccess)
}
