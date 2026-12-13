package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

var bodyTypes = []string{"none", "json", "graphql", "text", "form", "form-data"}

func bodyTypeLabel(t string) string {
	switch t {
	case "none":
		return "无"
	case "json":
		return "JSON"
	case "graphql":
		return "GraphQL"
	case "text":
		return "文本"
	case "form":
		return "表单"
	case "form-data":
		return "form-data"
	}
	return t
}

// syncURLParams keeps the URL and the params table in sync, both ways:
//   - a changed URL is the source: its query refreshes rows with the same key,
//     fills the blank rows, appends the rest, and rows it once supplied but no
//     longer has are removed;
//   - a changed table (a value, a row, an enable) is the source: the URL's
//     query is rebuilt from the enabled rows.
//
// Whichever changed is absorbed and remembered, so the two never bounce. It
// reports whether the URL was rewritten (the field needs a frame to show it).
func (m *model) syncURLParams() bool {
	base := m.t().url
	if i := strings.Index(base, "?"); i >= 0 {
		base = base[:i]
	}
	urlChanged := m.t().url != m.t().urlSeen
	tableFP := m.t().paramsFingerprint()
	tableChanged := tableFP != m.t().paramsSeen

	switch {
	case urlChanged:
		query, prevQuery := "", ""
		if i := strings.Index(m.t().url, "?"); i >= 0 {
			query = m.t().url[i+1:]
		}
		if i := strings.Index(m.t().urlSeen, "?"); i >= 0 {
			prevQuery = m.t().urlSeen[i+1:]
		}
		m.t().urlSeen = m.t().url
		m.absorbURLParams(query, prevQuery)
		m.t().paramsSeen = m.t().paramsFingerprint()
	case tableChanged:
		q := ""
		for _, r := range m.t().params {
			if r.Disabled || r.Key == "" {
				continue // empty-key rows stay out of the URL
			}
			if q != "" {
				q += "&"
			}
			q += queryLite(r.Key) + "=" + queryLite(r.Value)
		}
		if q != "" {
			base += "?" + q
		}
		m.t().url = base
		m.t().urlSeen = m.t().url
		m.t().paramsSeen = tableFP
		return true
	}
	return false
}

// absorbURLParams merges one query string into the params table: rows whose
// key the query has refresh from it, query keys without a row fill a blank
// row or are appended, and rows the previous URL carried but this query has
// dropped are removed.
func (m *model) absorbURLParams(query, prevQuery string) {
	var params []kv
	for _, part := range strings.Split(query, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		if k = queryDecode(k); k != "" {
			params = append(params, kv{Key: k, Value: queryDecode(v)})
		}
	}
	inQuery := map[string]bool{}
	for _, p := range params {
		inQuery[p.Key] = true
	}
	// rows whose key the query has refresh from it
	for i := range m.t().params {
		if inQuery[m.t().params[i].Key] {
			for _, p := range params {
				if p.Key == m.t().params[i].Key {
					m.t().params[i].Value = p.Value
				}
			}
		}
	}
	// query keys without a row: fill a blank slot, else append
	haveRow := map[string]bool{}
	for _, r := range m.t().params {
		if r.Key != "" {
			haveRow[r.Key] = true
		}
	}
	for _, p := range params {
		if haveRow[p.Key] {
			continue
		}
		placed := false
		for i := range m.t().params {
			if m.t().params[i].Key == "" && m.t().params[i].Value == "" && !m.t().params[i].Disabled {
				m.t().params[i].Key, m.t().params[i].Value = p.Key, p.Value
				placed = true
				break
			}
		}
		if !placed {
			m.t().params = append(m.t().params, p)
		}
		haveRow[p.Key] = true
	}
	// rows the previous URL carried and this query has dropped are removed
	prevKeys := map[string]bool{}
	for _, part := range strings.Split(prevQuery, "&") {
		if part == "" {
			continue
		}
		if k, _, _ := strings.Cut(part, "="); k != "" {
			if k = queryDecode(k); k != "" {
				prevKeys[k] = true
			}
		}
	}
	if len(prevKeys) > 0 {
		var kept []kv
		for _, r := range m.t().params {
			// blank rows stay (they are slots)
			if r.Key == "" || !prevKeys[r.Key] || inQuery[r.Key] {
				kept = append(kept, r)
			}
		}
		m.t().params = kept
	}
}

// paramsFingerprint is the table's change marker: the enabled rows, in order.
// Disabled rows only matter through their toggle, so the mark carries it.
func (t *tabState) paramsFingerprint() string {
	var b strings.Builder
	for _, r := range t.params {
		mark := "1"
		if r.Disabled {
			mark = "0"
		}
		b.WriteString(mark)
		b.WriteString(queryLite(r.Key))
		b.WriteString("=")
		b.WriteString(queryLite(r.Value))
		b.WriteString("&")
	}
	return b.String()
}

// queryDecode decodes one %xx/+ escape, returning the raw text on errors.
func queryDecode(s string) string {
	if v, err := url.QueryUnescape(s); err == nil {
		return v
	}
	return s
}

// queryLite encodes only what would break the query's shape — the separators,
// the escape marker, spaces and controls — and leaves 中文 and every other
// readable character as it is, so the URL bar never turns into %E9%A2….
// The real encoding happens at send time (buildURL/url.Parse).
func queryLite(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '&', '=', '#', '+', '%', '?', ' ':
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, "%%%02X", c)
			} else {
				b.WriteByte(c) // UTF-8 bytes of readable text pass through
			}
		}
	}
	return b.String()
}

func (m *model) requestPanel(c ui.C, theme *ui.Theme) {
	ui.Column(c).Height(m.split.Pos).Pad(10).Gap(8).Children(func() {
		m.tabStrip(c, theme)
		// The URL bar as its own card: method with its color dot, the address,
		// send and save — the row Postman centers the tool on.
		ui.Row(c).Pad(6).Gap(8).Background(theme.Card).Border(1, theme.Border).Radius(theme.Metrics.RadiusControl).Items(ui.Center).Children(func() {
			ui.Select(c, &m.t().method, httpMethods, nil).Icons(methodIcons)
			if ui.TextField(c, &m.t().url, "URL", "https://api.example.com/get").Grow(1).Submitted() {
				m.send()
			}
			if ui.Button(c, "发送").Icon(icoSend).Disabled(m.t().sending).Clicked() {
				m.send()
			}
			saveLabel := "保存到收藏"
			if _, editing := m.editingEntry(); editing {
				saveLabel = "保存修改"
			}
			if ui.Button(c, saveLabel).Outline().Icon(icoFolder).Tooltip("Ctrl+S").Clicked() {
				m.openSave()
			}
			// The environment is picked right where the request is made; it is
			// created, renamed and deleted from the 环境 tab. No Tooltip on a
			// Select: its node id is zero by design and Tooltip panics on it.
			ui.Select(c, &m.activeEnvName, m.envSetNames(), nil).MaxWidth(150)
		})
		// The two-way sync with the params table, against the URL as the field
		// just committed it. A rewritten URL needs one more frame to show.
		if m.syncURLParams() {
			c.Canvas().RequestFrame()
		}
		// The tab strip, the request-wide settings on its right.
		ui.Row(c).Gap(16).Items(ui.Center).Children(func() {
			ui.Tabs(c, &m.t().reqTab, []string{"参数", "认证", "请求头", "请求体", "断言"}, nil).Line()
			ui.Spacer(c)
			if e, editing := m.editingEntry(); editing {
				ui.Row(c).MaxWidth(200).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).Background(theme.Muted).Items(ui.Center).Gap(6).Hit(ui.ID(c), "正在编辑").Tooltip("正在编辑收藏中的接口，保存会更新它").Children(func() {
					ui.Icon(c, icoPencil)
					ui.Text(c, e.Name).FontSize(12).Muted().Ellipsis()
				})
			}
			ui.Checkbox(c, &m.t().followRedirects, "跟随重定向")
			codeBtn := ui.Button(c, "复制代码").Small().Ghost().Icon(icoCopy)
			if codeBtn.Clicked() {
				m.t().codeOpen = true
			}
			ui.Menu(c, codeBtn, &m.t().codeOpen, func(menu *ui.MenuItems) {
				if menu.Item("cURL").Clicked() {
					m.copyCode("curl")
				}
				if menu.Item("Go").Clicked() {
					m.copyCode("go")
				}
				if menu.Item("JavaScript").Clicked() {
					m.copyCode("javascript")
				}
				if menu.Item("Python").Clicked() {
					m.copyCode("python")
				}
			})
			if ui.Button(c, "新建").Small().Ghost().Clicked() {
				m.newRequest()
			}
		})
		switch m.t().reqTab {
		case "参数":
			m.kvPanel(c, theme, &m.t().paramList, &m.t().params, "添加参数", "参数", &m.t().bulkEdit, &m.t().bulkText)
		case "认证":
			m.authPanel(c, theme)
		case "请求头":
			m.kvPanel(c, theme, &m.t().headerList, &m.t().headers, "添加请求头", "请求头", &m.t().bulkEdit, &m.t().bulkText)
		case "请求体":
			m.bodyPanel(c, theme)
		case "断言":
			m.assertPanel(c, theme)
		}
	})
}

// kvPanel declares an editable key-value table, Postman-style: a bordered
// container with a 键/值 header, rows whose delete shows on hover, and a + row
// at its foot.
func (m *model) kvPanel(c ui.C, theme *ui.Theme, state *ui.ListState, items *[]kv, addLabel, bulkKey string, bulkEdit, bulkText *string) {
	ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
		ui.Row(c).PadX(10).PadY(7).Gap(4).Background(theme.Muted).Children(func() {
			ui.Text(c, "").Width(24)
			ui.Text(c, "键").Muted().FontSize(12).Grow(1)
			ui.Text(c, "值").Muted().FontSize(12).Grow(1)
			// the buttons live in the header band: below a growing textarea
			// they would be pushed past the card's clip and out of reach
			if *bulkEdit == bulkKey {
				if ui.Button(c, "应用").Small().Ghost().Tooltip("把文本写回表格").Clicked() {
					c.After(func() { m.applyBulkEdit(bulkKey, items, bulkEdit, bulkText) })
				}
				if ui.Button(c, "取消").Small().Ghost().Clicked() {
					c.After(func() { *bulkEdit = "" })
				}
			} else {
				if ui.Button(c, "批量").Small().Ghost().Tooltip("按行批量编辑：一行一条 键: 值").Clicked() {
					c.After(func() { m.toggleBulkEdit(bulkKey, items, bulkEdit, bulkText) })
				}
			}
			// the delete column's reservation: a fixed-width blank, not a
			// Spacer — a Spacer always grows and would squeeze the columns
			ui.Text(c, "").Width(32)
		})
		if *bulkEdit == bulkKey {
			// Postman's bulk edit: the table steps aside for a plain textarea,
			// one "key: value" pair per line (enabled rows only)
			ui.TextArea(c, bulkText, "批量编辑", "token: abc123\ntrace: on").Grow(1).Mono()
			return
		}
		if len(*items) == 0 {
			ui.Row(c).Pad(14).Center().Children(func() {
				ui.Text(c, "暂无内容，点下方「"+addLabel+"」新建一行。").Muted().FontSize(12)
			})
		}
		ui.List(c, state, len(*items), func(row ui.ListRow) {
			i := row.Index
			(*items)[i].Enabled = !(*items)[i].Disabled // the checkbox's mirror
			row.Element.PadX(10).PadY(3).Gap(4).Children(func() {
				if ui.Checkbox(row.C, &(*items)[i].Enabled, "").Self(ui.Center).Tooltip("启用或停用这一行").Changed() {
					c.After(func() { (*items)[i].Disabled = !(*items)[i].Enabled })
				}
				ui.TextField(row.C, &(*items)[i].Key, "键", "").Grow(1)
				ui.TextField(row.C, &(*items)[i].Value, "值", "").Grow(1)
				if ui.Button(row.C, "删除").Small().Ghost().Icon(icoTrash).IconOnly().Width(32).Tooltip("删除").
					Opacity(0).StateFrom(row.Element).Hover(ui.Look{}.Opacity(1)).Transition().Clicked() {
					c.After(func() { removeKV(items, i) })
				}
			})
		}).Label("键值列表").Grow(1)
		addRow(c, theme, addLabel, func() { *items = append(*items, kv{}) })
	})
}

// toggleBulkEdit enters a table's bulk-edit mode with the enabled rows as
// text, or (the table already being edited) leaves it via the same commit
// 应用 runs.
func (m *model) toggleBulkEdit(key string, items *[]kv, edit, text *string) {
	if *edit == key {
		m.applyBulkEdit(key, items, edit, text)
		return
	}
	*edit = key
	*text = buildBulkText(*items)
}

// applyBulkEdit replaces the table with what the textarea holds, then leaves
// bulk mode. Only enabled rows round-trip — the same rule Postman applies.
func (m *model) applyBulkEdit(key string, items *[]kv, edit, text *string) {
	if *edit != key {
		return
	}
	*items = parseBulkLines(*text)
	*edit = ""
}

// buildBulkText renders the enabled rows as "key: value" lines.
func buildBulkText(items []kv) string {
	var b strings.Builder
	for _, it := range items {
		if it.Disabled {
			continue
		}
		b.WriteString(it.Key + ": " + it.Value + "\n")
	}
	return b.String()
}

// parseBulkLines reads "key: value" lines back; blank lines and lines without
// a colon are skipped.
func parseBulkLines(s string) []kv {
	var out []kv
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		out = append(out, kv{Key: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
	}
	return out
}

// formPanel declares the fields of a multipart/form-data body, in the same
// bordered table the params and headers use.
func (m *model) formPanel(c ui.C, theme *ui.Theme) {
	ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
		ui.List(c, &m.t().formList, len(m.t().formFields), func(row ui.ListRow) {
			i := row.Index
			f := &m.t().formFields[i]
			f.Enabled = !f.Disabled
			row.Element.PadX(10).PadY(3).Gap(4).Items(ui.Center).Children(func() {
				if ui.Checkbox(row.C, &f.Enabled, "").Tooltip("启用或停用这一行").Changed() {
					c.After(func() { f.Disabled = !f.Enabled })
				}
				ui.TextField(row.C, &f.Key, "字段", "").Grow(1)
				if f.IsFile {
					ui.TextField(row.C, &f.FilePath, "文件", "").Grow(1)
				} else {
					ui.TextField(row.C, &f.Value, "值", "").Grow(1)
				}
				if ui.Button(row.C, "文件").Small().Ghost().Clicked() {
					c.After(func() { m.t().formFields[i].IsFile = !m.t().formFields[i].IsFile })
				}
				if f.IsFile {
					if ui.Button(row.C, "选择").Small().Ghost().Clicked() {
						if files, err := app.OpenFiles(app.OpenFileOptions{Title: "选择文件"}); err == nil && len(files) > 0 {
							c.After(func() { m.t().formFields[i].FilePath = files[0] })
						}
					}
				}
				if ui.Button(row.C, "删除").Small().Ghost().Icon(icoTrash).IconOnly().Width(32).Tooltip("删除").
					Opacity(0).StateFrom(row.Element).Hover(ui.Look{}.Opacity(1)).Transition().Clicked() {
					c.After(func() { m.removeFormField(i) })
				}
			})
		}).Label("表单字段").Grow(1)
		addRow(c, theme, "添加字段", func() { m.t().formFields = append(m.t().formFields, formField{}) })
	})
}

// authTypes are the auth panel's kinds; authConfig.Type stores the key, the
// panel shows the label.
var authTypes = []string{"", "basic", "bearer", "apikey", "oauth2"}

func authTypeLabel(t string) string {
	switch t {
	case "":
		return "无"
	case "none":
		return "显式无鉴权"
	case "basic":
		return "Basic"
	case "bearer":
		return "Bearer"
	case "apikey":
		return "API Key"
	case "oauth2":
		return "OAuth 2.0"
	}
	return t
}

// authHint says what the panel will send, so the user sees the effect without
// opening a response's headers.
func authHint(a authConfig) string {
	switch a.Type {
	case "basic":
		return "发送请求头 Authorization: Basic（用户名:密码 的 Base64）"
	case "bearer":
		return "发送请求头 Authorization: Bearer <token>"
	case "apikey":
		if a.Key != "" {
			return "发送请求头 " + a.Key + ": <值>"
		}
		return "发送一个自定义请求头"
	case "oauth2":
		return "自动获取 Access Token 并附带 Authorization: Bearer"
	case "none":
		return "不发送认证头，并覆盖所在分组及上级分组的鉴权"
	}
	return ""
}

// authChoices offers 显式无鉴权 only when there is a folder auth to override
// (or when the current choice already is one), keeping the usual list short.
func (m *model) authChoices(t *tabState) []string {
	inherited := m.groupAuthFor(m.activeGroup())
	if t.auth.Type == "none" || (inherited.Type != "" && inherited.Type != "none") {
		return append(append([]string(nil), authTypes...), "none")
	}
	return authTypes
}

// authPanel declares the request's authorization: a kind and the fields it
// needs. Nothing is stored as a header — the header is synthesized at send
// time, so the 请求头 table keeps only what the user typed.
func (m *model) authPanel(c ui.C, theme *ui.Theme) {
	t := m.t()
	ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
		ui.Row(c).PadX(10).PadY(7).Gap(12).Items(ui.Center).Background(theme.Muted).Children(func() {
			ui.Text(c, "类型").Muted().FontSize(12)
			ui.Choice(c, &t.auth.Type, m.authChoices(t), authTypeLabel)
			if t.auth.Type == "oauth2" {
				m.oauthHeader(c, t)
			} else {
				ui.Spacer(c)
				if h := authHint(t.auth); h != "" {
					ui.Text(c, h).Muted().FontSize(12).Ellipsis()
				}
			}
		})
		ui.Column(c).Grow(1).Pad(10).Gap(8).Children(func() {
			switch t.auth.Type {
			case "basic":
				ui.Row(c).Gap(8).Children(func() {
					ui.TextField(c, &t.auth.Username, "用户名", "username").Grow(1)
					ui.TextField(c, &t.auth.Password, "密码", "••••••").Grow(1).Secure()
				})
			case "bearer":
				ui.TextField(c, &t.auth.Token, "Token", "粘贴访问令牌，可用 {{变量}}").Secure()
			case "apikey":
				ui.Row(c).Gap(8).Children(func() {
					ui.TextField(c, &t.auth.Key, "头名", "X-API-Key").Width(220)
					ui.TextField(c, &t.auth.Value, "值", "").Grow(1).Secure()
				})
			case "oauth2":
				m.oauthPanel(c, t)
			case "":
				if inherited := m.groupAuthFor(m.activeGroup()); inherited.Type != "" && inherited.Type != "none" {
					emptyState(c, theme, icoLock, "继承分组鉴权",
						"发送时使用 "+m.activeGroup()+" 的 "+authTypeLabel(inherited.Type)+" 鉴权；选择 显式无鉴权 可关闭")
				} else {
					emptyState(c, theme, icoLock, "无需认证", "选择 Basic、Bearer、API Key 或 OAuth 2.0，请求头会自动生成")
				}
			}
			if t.auth.Type != "" {
				ui.Text(c, "认证不影响下方请求头表；同名头以请求头表为准。").Muted().FontSize(12)
			}
		})
	})
}

// oauthHeader puts the token state and the flow controls in the panel's header
// band: below the fields they would be clipped by a short editor pane, the
// same reason the kv tables keep their buttons here.
func (m *model) oauthHeader(c ui.C, t *tabState) {
	status := ""
	cfg := oauthSettingsOf(t.auth, m.activeEnvs())
	if cfg != nil {
		if m.oauthBusy {
			status = "等待浏览器完成授权…"
		} else {
			status = oauthStatusText(*cfg)
		}
	}
	ui.Text(c, status).Muted().FontSize(12).Grow(1).Ellipsis()
	if normalizeOAuthGrant(t.auth.OAuthGrant) == "authorization_code" {
		if ui.Button(c, "获取 Token").Small().Outline().Icon(icoLock).Disabled(m.oauthBusy).
			Tooltip("打开浏览器完成授权，回调到本机后自动换取 Token").Clicked() {
			cfg := oauthSettingsOf(t.auth, m.activeEnvs())
			if cfg != nil {
				c.After(func() {
					m.oauthSeq++
					m.oauthBusy = true
					m.oauthFlowKey = &oauthFlowKey{
						cfg: *cfg, nonce: m.oauthSeq,
						tlsSkipVerify: m.tlsSkipVerify, tlsCACert: m.tlsCACert,
						proxyMode: m.proxyMode, proxyURL: m.proxyURL,
					}
					m.invalidate()
				})
			}
		}
	}
	if ui.Button(c, "清除").Small().Ghost().Tooltip("丢弃内存里缓存的 Token").Clicked() {
		cfg := oauthSettingsOf(t.auth, m.activeEnvs())
		if cfg != nil {
			c.After(func() {
				oauthCacheDelete(*cfg)
				m.toaster.Show("已清除", "OAuth2 Token 已从内存缓存移除", ui.ToastSuccess)
				m.invalidate()
			})
		}
	}
}

// oauthPanel is the OAuth 2.0 section of the auth panel: the grant, its
// endpoints and credentials. Only the authorization-code grant needs a browser
// round trip; the other two fetch a token inside the send itself.
func (m *model) oauthPanel(c ui.C, t *tabState) {
	grant := normalizeOAuthGrant(t.auth.OAuthGrant)
	ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, "授权方式").Muted().FontSize(12)
		ui.Choice(c, &t.auth.OAuthGrant, oauthGrants, oauthGrantLabel)
		ui.Choice(c, &t.auth.OAuthAuthStyle, oauthAuthStyles, oauthAuthStyleLabel)
		ui.TextField(c, &t.auth.OAuthClientID, "Client ID", "client id").Grow(1)
		ui.TextField(c, &t.auth.OAuthClientSecret, "Client Secret", "secret").Grow(1).Secure()
	})
	ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
		if grant == "authorization_code" {
			ui.TextField(c, &t.auth.OAuthAuthURL, "授权地址", "https://example.com/oauth/authorize").Grow(1)
		}
		ui.TextField(c, &t.auth.OAuthTokenURL, "Token URL", "https://example.com/oauth/token").Grow(1)
	})
	ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
		ui.TextField(c, &t.auth.OAuthScope, "Scope", "read write").Grow(1)
		if grant == "authorization_code" {
			ui.TextField(c, &t.auth.OAuthRedirect, "回调地址", "留空自动使用本机随机端口").Width(300)
		}
		if grant == "password" {
			ui.TextField(c, &t.auth.OAuthUser, "用户名", "username").Width(180)
			ui.TextField(c, &t.auth.OAuthPass, "密码", "").Width(180).Secure()
		}
	})
}

// assertPanel edits a request's declarative checks: one row per assertion —
// its kind, what to check, and for JSON paths what the value should equal.
// The results show under the response and in collection runs.
func (m *model) assertPanel(c ui.C, theme *ui.Theme) {
	ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
		ui.List(c, &m.t().assertList, len(m.t().assertions), func(row ui.ListRow) {
			i := row.Index
			a := &m.t().assertions[i]
			row.Element.PadX(10).PadY(3).Gap(6).Items(ui.Center).Children(func() {
				ui.Choice(row.C, &a.Kind, assertKinds, assertKindLabel)
				switch a.Kind {
				case "json":
					ui.TextField(row.C, &a.Target, "路径", "data.items[0].id").Grow(1)
					ui.TextField(row.C, &a.Value, "期望值", "").Grow(1)
					ui.Checkbox(row.C, &a.Save, "存变量").Tooltip("响应落地时把该路径的实际值写入当前环境（变量名取路径末段）")
				case "contains":
					ui.TextField(row.C, &a.Target, "包含文本", "成功").Grow(1)
					ui.Text(row.C, "").Grow(1)
				default:
					ui.TextField(row.C, &a.Target, "状态码", "200").Grow(1)
					ui.Text(row.C, "").Grow(1)
				}
				if ui.Button(row.C, "删除").Small().Ghost().Icon(icoTrash).IconOnly().Width(32).Tooltip("删除").
					Opacity(0).StateFrom(row.Element).Hover(ui.Look{}.Opacity(1)).Transition().Clicked() {
					idx := i
					c.After(func() { m.removeAssertion(idx) })
				}
			})
		}).Label("断言列表").Grow(1)
		addRow(c, theme, "添加断言", func() { m.t().assertions = append(m.t().assertions, assertion{Kind: "status"}) })
		ui.Row(c).PadX(10).PadY(6).Children(func() {
			ui.Text(c, "支持 {{环境变量}}；JSON 路径按 点.分层 与 [下标] 取值。结果随响应显示，集合运行时计入统计。").Muted().FontSize(12)
		})
	})
}

func (m *model) removeAssertion(i int) {
	if i < 0 || i >= len(m.t().assertions) {
		return
	}
	m.t().assertions = append(m.t().assertions[:i], m.t().assertions[i+1:]...)
}

// bodyCheck is the live JSON validation of the request body.
type bodyCheck struct {
	valid bool
	line  int
	col   int
	msg   string
}

// checkBodyJSON re-validates the body when it changed: valid, or the first
// syntax error with its line and column.
func (t *tabState) checkBodyJSON() {
	if t.body == t.bodySeen {
		return
	}
	t.bodySeen = t.body
	raw := strings.TrimSpace(t.body)
	if raw == "" {
		t.bodyCheck = bodyCheck{valid: true}
		return
	}
	if json.Valid([]byte(raw)) {
		t.bodyCheck = bodyCheck{valid: true}
		return
	}
	line, col, msg := 0, 0, ""
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		msg = err.Error()
		var offset int64
		if se, ok := err.(*json.SyntaxError); ok {
			offset = se.Offset
		} else if te, ok := err.(*json.UnmarshalTypeError); ok {
			offset = te.Offset
		}
		if offset > 0 {
			// the scanner reports after consuming the offending byte, so the
			// column points at that byte itself
			before := raw[:min(int(offset)-1, len(raw))]
			line = 1 + strings.Count(before, "\n")
			if nl := strings.LastIndexByte(before, '\n'); nl >= 0 {
				col = len([]rune(before[nl+1:])) + 1
			} else {
				col = len([]rune(before)) + 1
			}
		}
	}
	t.bodyCheck = bodyCheck{valid: false, line: line, col: col, msg: msg}
}

// formatBodyJSON pretty-prints the body with two-space indentation.
func (m *model) formatBodyJSON() {
	raw := strings.TrimSpace(m.t().body)
	if raw == "" {
		return
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err != nil {
		m.toaster.Show("格式化失败", "JSON 无效，无法格式化", ui.ToastError)
		return
	}
	m.t().body = buf.String()
	m.t().checkBodyJSON()
}

func (m *model) bodyPanel(c ui.C, theme *ui.Theme) {
	ui.Column(c).Grow(1).Gap(8).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Choice(c, &m.t().bodyType, bodyTypes, bodyTypeLabel)
			if m.t().bodyType != "none" {
				ui.Text(c, "在下方编辑请求体").Muted()
			}
		})
		switch m.t().bodyType {
		case "form-data":
			m.formPanel(c, theme)
		case "none":
			ui.Text(c, "该请求不携带请求体。GET、DELETE 等通常选「无」；要发数据请选 JSON、GraphQL 或表单。").Muted().FontSize(12)
		case "graphql":
			// side by side, both growing: stacked, a growing Query pushes the
			// Variables editor past the panel's clip and out of reach
			ui.Row(c).Gap(12).Grow(1).Children(func() {
				ui.Column(c).Gap(6).Grow(1).Children(func() {
					ui.Text(c, "Query").Muted().FontSize(12)
					ui.TextArea(c, &m.t().gqlQuery, "GraphQL Query", "query user($id: ID!) {\n  user(id: $id) {\n    name\n  }\n}").Grow(1).Mono()
				})
				ui.Column(c).Gap(6).Grow(1).Children(func() {
					ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, "Variables（JSON）").Muted().FontSize(12)
						if v := strings.TrimSpace(m.t().gqlVars); v != "" && !json.Valid([]byte(v)) {
							ui.Text(c, "✗ 不是有效 JSON，发送时将不带变量").FontSize(12).Color(theme.Danger)
						}
					})
					ui.TextArea(c, &m.t().gqlVars, "GraphQL Variables", "{\n  \"id\": \"1\"\n}").Grow(1).Mono()
				})
			})
			ui.Text(c, "发送时合成 {\"query\":…,\"variables\":…}，Content-Type 为 application/json；两处都可用 {{变量}} 和 {{$动态值}}。").Muted().FontSize(12)
		case "json":
			before := m.t().body
			m.t().checkBodyJSON()
			ui.Row(c).Gap(12).Items(ui.Center).Children(func() {
				if ui.Button(c, "格式化").Small().Ghost().Tooltip("Ctrl+B").Clicked() {
					m.formatBodyJSON()
				}
				ui.Spacer(c)
				if m.t().bodyCheck.valid {
					if m.t().body != "" {
						ui.Row(c).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).Background(theme.Muted).Center().Children(func() {
							ui.Text(c, "✓ 有效 JSON").FontSize(12).Color(theme.Success)
						})
					}
				} else {
					ui.Row(c).MaxWidth(420).PadX(8).Height(22).Radius(theme.Metrics.RadiusControl).Background(theme.Muted).Items(ui.Center).Gap(6).Children(func() {
						ui.Text(c, fmt.Sprintf("✗ 第 %d 行 第 %d 列", m.t().bodyCheck.line, m.t().bodyCheck.col)).FontSize(12).Color(theme.Danger)
						ui.Text(c, m.t().bodyCheck.msg).FontSize(12).Muted().Grow(1).Ellipsis()
					})
				}
			})
			ui.TextArea(c, &m.t().body, "请求体编辑器", "").Grow(1).Mono()
			if ui.Shortcut(c, ui.Primary, "b") {
				m.formatBodyJSON()
			}
			if m.t().body != before {
				// the editor committed a new value this paint: one more frame
				// lets the check and the chip catch up
				c.Canvas().RequestFrame()
			}
		default:
			ui.TextArea(c, &m.t().body, "请求体编辑器", "").Grow(1).Mono()
		}
	})
}

func (m *model) removeFormField(i int) {
	if i < 0 || i >= len(m.t().formFields) {
		return
	}
	m.t().formFields = append(m.t().formFields[:i], m.t().formFields[i+1:]...)
}

func (m *model) copyCode(lang string) {
	code := generateCode(lang, m.buildOutgoing(), m.t().followRedirects)
	_ = app.SetClipboardText(code)
	m.toaster.Show("已复制", langLabel(lang)+" 代码已复制到剪贴板", ui.ToastSuccess)
}
