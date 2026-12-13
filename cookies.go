package main

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// sessionJar is the app's shared cookie store: every send, collection run and
// redirect uses it, so a login made once stays alive across tabs and requests.
// It wraps the standard jar to remember the URLs cookies were set from — the
// jar interface alone cannot enumerate what it holds, and the Cookie manager
// needs that list. Nothing is persisted: cookies live for this session only.
type sessionJar struct {
	mu   sync.Mutex
	jar  *cookiejar.Jar
	seen map[string]*url.URL
}

// cookies returns the jar's cookies for u, for protocols that do their own
// handshake (WebSocket) instead of going through http.Client.
func (j *sessionJar) cookies(u *url.URL) []*http.Cookie {
	if j == nil || j.jar == nil || u == nil {
		return nil
	}
	return j.jar.Cookies(u)
}

func newSessionJar() *sessionJar {
	jar, _ := cookiejar.New(nil)
	return &sessionJar{jar: jar, seen: map[string]*url.URL{}}
}

// cookieOriginKey identifies one URL path's origin, without the query.
func cookieOriginKey(u *url.URL) (string, *url.URL) {
	if u == nil || u.Host == "" {
		return "", nil
	}
	scheme := u.Scheme
	if scheme == "" {
		scheme = "http"
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	origin := &url.URL{Scheme: scheme, Host: u.Host, Path: path}
	return scheme + "://" + u.Host + path, origin
}

func (s *sessionJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key, origin := cookieOriginKey(u); key != "" {
		s.seen[key] = origin
	}
	s.jar.SetCookies(u, cookies)
}

func (s *sessionJar) Cookies(u *url.URL) []*http.Cookie {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jar.Cookies(u)
}

// cookieRow is one cookie as the manager shows it.
type cookieRow struct {
	Domain   string
	Path     string
	Name     string
	Value    string
	Secure   bool
	HTTPOnly bool
	Session  bool
	Expires  time.Time
}

// list returns every cookie the jar holds, deduplicated across the origins it
// learned and ordered by domain, path and name.
func (s *sessionJar) list() []cookieRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	origins := make([]*url.URL, 0, len(s.seen))
	for _, u := range s.seen {
		origins = append(origins, u)
	}
	sort.Slice(origins, func(i, j int) bool {
		if origins[i].Host != origins[j].Host {
			return origins[i].Host < origins[j].Host
		}
		return origins[i].Path < origins[j].Path
	})
	seen := map[string]bool{}
	var rows []cookieRow
	for _, u := range origins {
		for _, ck := range s.jar.Cookies(u) {
			if ck == nil {
				continue
			}
			domain := ck.Domain
			if domain == "" {
				domain = u.Hostname()
			}
			key := domain + "\x00" + ck.Path + "\x00" + ck.Name
			if seen[key] {
				continue
			}
			seen[key] = true
			rows = append(rows, cookieRow{
				Domain:   domain,
				Path:     ck.Path,
				Name:     ck.Name,
				Value:    ck.Value,
				Secure:   ck.Secure,
				HTTPOnly: ck.HttpOnly,
				Session:  ck.Expires.IsZero(),
				Expires:  ck.Expires,
			})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Domain != rows[j].Domain {
			return rows[i].Domain < rows[j].Domain
		}
		if rows[i].Path != rows[j].Path {
			return rows[i].Path < rows[j].Path
		}
		return rows[i].Name < rows[j].Name
	})
	return rows
}

// clear drops every cookie, for the manager's 清空全部 action.
func (s *sessionJar) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	jar, _ := cookiejar.New(nil)
	s.jar = jar
	s.seen = map[string]*url.URL{}
}

// cookieDomainLabel is the manager row's scope, e.g. "example.com /api".
func cookieDomainLabel(domain, path string) string {
	if path == "" {
		path = "/"
	}
	if domain == "" {
		return path
	}
	return strings.TrimSuffix(domain, ".") + " " + path
}
