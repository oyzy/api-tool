package main

import "strings"

// maskedSecret replaces a sensitive value in the UI and in history snapshots.
// The same marker everywhere makes a redacted value easy to recognise.
const maskedSecret = "••••••"

// sensitiveHeader reports whether a header's value is a credential that should
// not be shown or written to the history file by default.
func sensitiveHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie",
		"x-api-key", "api-key", "x-auth-token", "x-access-token":
		return true
	}
	return false
}

// maskHeaderValue hides the secret part of a sensitive header. Authorization
// keeps its scheme ("Bearer ••••••") and cookie headers keep their names and
// attributes, so the shape stays readable without the secret.
func maskHeaderValue(name, value string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "proxy-authorization":
		if i := strings.IndexByte(value, ' '); i > 0 {
			return value[:i+1] + maskedSecret
		}
		return maskedSecret
	case "cookie", "set-cookie":
		return maskCookieValue(value, strings.EqualFold(strings.TrimSpace(name), "set-cookie"))
	}
	return maskedSecret
}

// maskCookieValue replaces every cookie value, keeping names and Set-Cookie's
// attributes (Path, Domain, Expires, …) so a reader still sees the scope.
func maskCookieValue(value string, setCookie bool) string {
	parts := strings.Split(value, ";")
	for i, part := range parts {
		name, _, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if setCookie && cookieAttribute(strings.TrimSpace(name)) {
			continue
		}
		parts[i] = name + "=" + maskedSecret
	}
	return strings.Join(parts, ";")
}

func cookieAttribute(name string) bool {
	switch strings.ToLower(name) {
	case "path", "domain", "expires", "max-age", "samesite":
		return true
	}
	return false
}

// redactHeaders returns a copy with sensitive values masked; the live response
// keeps its real headers for sending and display.
func redactHeaders(headers []kv) []kv {
	if len(headers) == 0 {
		return nil
	}
	out := make([]kv, len(headers))
	for i, h := range headers {
		out[i] = h
		if sensitiveHeader(h.Key) {
			out[i].Value = maskHeaderValue(h.Key, h.Value)
		}
	}
	return out
}

// redactHistoryHeaders sanitizes snapshots written before redaction existed:
// a store loaded from disk is cleaned in memory, so the next save writes the
// masked values instead of leaving old cookies and tokens behind.
func redactHistoryHeaders(history []savedRequest) {
	for i := range history {
		for j := range history[i].RespHeaders {
			h := &history[i].RespHeaders[j]
			if sensitiveHeader(h.Key) {
				h.Value = maskHeaderValue(h.Key, h.Value)
			}
		}
	}
}

// hasSensitiveHeader tells the response header panel whether a reveal toggle
// is worth showing.
func hasSensitiveHeader(headers []kv) bool {
	for _, h := range headers {
		if sensitiveHeader(h.Key) {
			return true
		}
	}
	return false
}
