package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// curlRequest is what parsing a pasted cURL command yields — exactly the
// editor's fields, so applying it fills the request panel.
type curlRequest struct {
	method          string
	url             string
	params          []kv
	headers         []kv
	body            string
	bodyType        string // "json" | "form" | "text" | "" (= none)
	formFields      []formField
	followRedirects bool
}

var errCurlEmpty = errors.New("粘贴的内容里没有 cURL 命令")

// curlTokens splits a pasted cURL command into argv the way the shell would:
// '…' is literal; "…" honours \ escapes; and inside cmd-style ^"…" quotes a
// doubled ^"^" is one literal quote while the other ^x sequences strip the
// caret. \ or ^ before a newline joins lines (bash and cmd continuations),
// and in cmd quotes ^ plus two newlines keeps a newline inside the argument
// (Chrome's "Copy as cURL (cmd)").
func curlTokens(text string) []string {
	var tokens []string
	var cur strings.Builder
	hasToken := false
	inSingle, inDouble, winQuote := false, false, false
	flush := func() {
		if hasToken {
			tokens = append(tokens, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	at := func(i int) byte {
		if i < len(text) {
			return text[i]
		}
		return 0
	}
	newlineLen := func(i int) int {
		if at(i) == '\r' && at(i+1) == '\n' {
			return 2
		}
		if at(i) == '\n' || at(i) == '\r' {
			return 1
		}
		return 0
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case inSingle:
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
		case inDouble:
			switch {
			case c == '"' && !winQuote:
				inDouble = false
			case c == '"':
				// A bare quote closes even a cmd argument; Chrome itself always
				// writes the closing caret, but hand-edited input may not.
				inDouble = false
				winQuote = false
			case c == '^' && winQuote && at(i+1) == '"' && at(i+2) == '^' && at(i+3) == '"':
				// Chrome writes a literal quote inside a cmd argument as ^"^".
				cur.WriteByte('"')
				i += 3
			case c == '^' && winQuote && at(i+1) == '"':
				inDouble = false
				winQuote = false
				i++
			case c == '^' && winQuote && newlineLen(i+1) > 0:
				cur.WriteByte('\n')
				i += newlineLen(i + 1)
				if n := newlineLen(i + 1); n > 0 {
					i += n
				}
			case c == '^' && winQuote && i+1 < len(text):
				i++
				cur.WriteByte(text[i])
			case c == '\\' && i+1 < len(text):
				i++
				if n := text[i]; n == '"' || n == '\\' || n == '$' || n == '`' {
					cur.WriteByte(n)
				} else {
					cur.WriteByte('\\')
					cur.WriteByte(n)
				}
			default:
				cur.WriteByte(c)
			}
		case c == '\'':
			inSingle = true
			hasToken = true
		case c == '$' && at(i+1) == '\'':
			inSingle = true
			hasToken = true
			i++
		case c == '"':
			inDouble = true
			winQuote = false
			hasToken = true
		case c == '^' && at(i+1) == '"':
			inDouble = true
			winQuote = true
			hasToken = true
			i++
		case (c == '\\' || c == '^') && newlineLen(i+1) > 0:
			i += newlineLen(i + 1) // line continuation
		case c == '\\' && i+1 < len(text):
			i++
			cur.WriteByte(text[i])
			hasToken = true
		case c == '^' && i+1 < len(text):
			i++
			cur.WriteByte(text[i])
			hasToken = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
		default:
			cur.WriteByte(c)
			hasToken = true
		}
	}
	flush()
	return tokens
}

// isCurlCommand reports whether tok names the curl binary: "curl", "curl.exe"
// or a path ending in either.
func isCurlCommand(tok string) bool {
	if i := strings.LastIndexAny(tok, `/\`); i >= 0 {
		tok = tok[i+1:]
	}
	return strings.ToLower(strings.TrimSuffix(tok, ".exe")) == "curl"
}

// parseCurl parses a pasted cURL command into the editor's fields.
func parseCurl(text string) (curlRequest, error) {
	tokens := curlTokens(text)
	if len(tokens) == 0 {
		return curlRequest{}, errCurlEmpty
	}
	var req curlRequest
	req.method = "GET"
	var bodyParts []string
	getFlag := false
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if i == 0 && isCurlCommand(tok) {
			continue
		}
		arg := func() (string, bool) {
			if i+1 < len(tokens) {
				i++
				return tokens[i], true
			}
			return "", false
		}
		switch tok {
		case "-X", "--request":
			if v, ok := arg(); ok {
				req.method = strings.ToUpper(v)
			}
		case "--url":
			if v, ok := arg(); ok {
				req.url = v
			}
		case "-H", "--header":
			if v, ok := arg(); ok {
				if k, value, ok2 := strings.Cut(v, ":"); ok2 {
					req.headers = append(req.headers, kv{Key: strings.TrimSpace(k), Value: strings.TrimSpace(value)})
				}
			}
		case "-d", "--data", "--data-raw", "--data-ascii", "--data-binary", "--data-urlencode":
			if v, ok := arg(); ok {
				bodyParts = append(bodyParts, v)
			}
		case "-F", "--form":
			if v, ok := arg(); ok {
				if name, value, ok2 := strings.Cut(v, "="); ok2 && name != "" {
					if strings.HasPrefix(value, "@") {
						req.formFields = append(req.formFields, formField{Key: name, Value: value[1:], IsFile: true, FilePath: value[1:]})
					} else {
						req.formFields = append(req.formFields, formField{Key: name, Value: value})
					}
				}
			}
		case "-u", "--user":
			if v, ok := arg(); ok {
				req.headers = append(req.headers, kv{Key: "Authorization", Value: "Basic " + base64.StdEncoding.EncodeToString([]byte(v))})
			}
		case "-A", "--user-agent":
			if v, ok := arg(); ok {
				req.headers = append(req.headers, kv{Key: "User-Agent", Value: v})
			}
		case "-e", "--referer":
			if v, ok := arg(); ok {
				req.headers = append(req.headers, kv{Key: "Referer", Value: v})
			}
		case "-b", "--cookie":
			if v, ok := arg(); ok {
				req.headers = append(req.headers, kv{Key: "Cookie", Value: v})
			}
		case "-L", "--location":
			req.followRedirects = true
		case "-I", "--head":
			req.method = "HEAD"
		case "-G", "--get":
			getFlag = true
		case "-o", "--output", "-T", "--upload-file", "-D", "--dump-header",
			"-m", "--max-time", "--connect-timeout", "--retry", "-x", "--proxy":
			// flags whose argument we ignore — eat it when it is separate
			if i+1 < len(tokens) && !strings.HasPrefix(tokens[i+1], "-") {
				i++
			}
		case "-O", "-k", "--insecure", "-s", "--silent", "-S", "--show-error", "-v", "--verbose",
			"-i", "--include", "--compressed", "-n", "--no-buffer":
			// no-argument flags with no effect on the request
		default:
			if !strings.HasPrefix(tok, "-") && req.url == "" {
				req.url = tok
			}
		}
	}
	if req.url == "" {
		return req, errors.New("没有找到请求地址")
	}
	if getFlag && len(bodyParts) > 0 {
		// curl -G moves the data into the query: the params table shows it
		for _, part := range strings.Split(strings.Join(bodyParts, "&"), "&") {
			if part == "" {
				continue
			}
			k, v, _ := strings.Cut(part, "=")
			if k = queryDecode(k); k != "" {
				req.params = append(req.params, kv{Key: k, Value: queryDecode(v)})
			}
		}
		bodyParts = nil
		req.method = "GET"
	}
	if len(bodyParts) > 0 {
		req.body = strings.Join(bodyParts, "&")
		if req.method == "GET" {
			req.method = "POST" // curl -d implies POST
		}
		req.bodyType = sniffBodyType(req.body, req.headers)
	}
	return req, nil
}

// sniffBodyType picks the editor's body type: the Content-Type header first,
// then the body's own shape.
func sniffBodyType(body string, headers []kv) string {
	for _, h := range headers {
		if strings.EqualFold(h.Key, "Content-Type") {
			ct := strings.ToLower(h.Value)
			switch {
			case strings.Contains(ct, "json"):
				return "json"
			case strings.Contains(ct, "x-www-form-urlencoded"):
				return "form"
			}
		}
	}
	t := strings.TrimSpace(body)
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		if json.Valid([]byte(t)) {
			return "json"
		}
	}
	if looksFormEncoded(t) {
		return "form"
	}
	return "text"
}

// looksFormEncoded reports whether s reads like k=v&k=v pairs.
func looksFormEncoded(s string) bool {
	parts := strings.Split(s, "&")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || !strings.Contains(p, "=") {
			return false
		}
	}
	return true
}
