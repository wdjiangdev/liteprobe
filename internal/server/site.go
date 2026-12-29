package server

import (
	"encoding/json"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---------- private site & share links ----------

const shareCookie = "lp_share"

func (s *Server) validShare(tok string) bool {
	if tok == "" {
		return false
	}
	now := time.Now().Unix()
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	for _, sh := range s.store.D.Settings.Shares {
		if sh.Token == tok && (sh.Expires == 0 || sh.Expires > now) {
			return true
		}
	}
	return false
}

// canView reports whether the request may see public pages/data.
func (s *Server) canView(r *http.Request) bool {
	s.store.mu.RLock()
	private := s.store.D.Settings.Private
	s.store.mu.RUnlock()
	if !private || s.isAdmin(r) {
		return true
	}
	if c, err := r.Cookie(shareCookie); err == nil && s.validShare(c.Value) {
		return true
	}
	return false
}

// viewGuard protects public JSON endpoints of a private site.
func (s *Server) viewGuard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.canView(r) {
			httpErr(w, 401, "私有站点，请登录或使用分享链接")
			return
		}
		h(w, r)
	}
}

// pageGuard handles ?share= links and sends visitors of a private site to the login page.
func (s *Server) pageGuard(w http.ResponseWriter, r *http.Request) bool {
	if tok := r.URL.Query().Get("share"); tok != "" {
		if s.validShare(tok) {
			maxAge := 30 * 86400
			s.store.mu.RLock()
			for _, sh := range s.store.D.Settings.Shares {
				if sh.Token == tok && sh.Expires > 0 {
					maxAge = int(sh.Expires - time.Now().Unix())
				}
			}
			s.store.mu.RUnlock()
			secure := s.requestHTTPS(r)
			http.SetCookie(w, &http.Cookie{Name: shareCookie, Value: tok, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
			q := r.URL.Query()
			q.Del("share")
			http.Redirect(w, r, localPath(r.URL.Path, q.Encode()), http.StatusFound)
			return false
		}
	}
	if !s.canView(r) {
		http.Redirect(w, r, "/admin?private=1", http.StatusFound)
		return false
	}
	return true
}

func (s *Server) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string
		Hours float64
	}
	decode(r, &req)
	sh := &Share{Token: RandHex(16), Name: clip(strings.TrimSpace(req.Name), 50), Created: time.Now().Unix()}
	if req.Hours > 0 {
		hours := req.Hours
		if hours > 24*365 { // cap share lifetime at a year; also stops Duration overflow
			hours = 24 * 365
		}
		sh.Expires = time.Now().Add(time.Duration(hours * float64(time.Hour))).Unix()
	}
	s.store.mu.Lock()
	now := time.Now().Unix()
	keep := []*Share{}
	for _, x := range s.store.D.Settings.Shares {
		if x.Expires == 0 || x.Expires > now {
			keep = append(keep, x)
		}
	}
	s.store.D.Settings.Shares = append(keep, sh)
	base := s.baseURL(r, s.store.D.Settings.BaseURL)
	s.store.mu.Unlock()
	s.saveLogged()
	writeJSON(w, map[string]any{"ok": true, "token": sh.Token, "url": base + "/?share=" + url.QueryEscape(sh.Token)})
}

func (s *Server) handleShareDelete(w http.ResponseWriter, r *http.Request) {
	var req struct{ Token string }
	decode(r, &req)
	s.store.mu.Lock()
	keep := []*Share{}
	for _, x := range s.store.D.Settings.Shares {
		if x.Token != req.Token {
			keep = append(keep, x)
		}
	}
	s.store.D.Settings.Shares = keep
	s.store.mu.Unlock()
	s.saveLogged()
	writeJSON(w, ok())
}

// ---------- page customisation ----------

// customize injects description, favicon and custom header/footer HTML into a public page.
func (s *Server) customize(b []byte) []byte {
	s.store.mu.RLock()
	st := s.store.D.Settings
	s.store.mu.RUnlock()
	page := string(b)
	var head string
	if st.SiteDesc != "" {
		head += `<meta name="description" content="` + html.EscapeString(st.SiteDesc) + `">`
	}
	if st.Favicon != "" && (strings.HasPrefix(st.Favicon, "https://") || strings.HasPrefix(st.Favicon, "http://") || strings.HasPrefix(st.Favicon, "/") || strings.HasPrefix(st.Favicon, "data:image/")) {
		page = strings.Replace(page, `<link rel="icon" href="/icon.svg" type="image/svg+xml">`, "", 1)
		head += `<link rel="icon" href="` + html.EscapeString(st.Favicon) + `">`
	}
	if st.SiteTitle != "" {
		page = replaceTitle(page, st.SiteTitle)
	}
	if head != "" {
		page = strings.Replace(page, "</head>", head+"</head>", 1)
	}
	if st.HeaderHTML != "" {
		if i := strings.Index(page, "<body"); i >= 0 {
			if j := strings.Index(page[i:], ">"); j >= 0 {
				p := i + j + 1
				page = page[:p] + `<div class="lp-custom-header">` + st.HeaderHTML + `</div>` + page[p:]
			}
		}
	}
	if st.FooterHTML != "" {
		page = strings.Replace(page, "</body>", `<div class="lp-custom-footer">`+st.FooterHTML+`</div></body>`, 1)
	}
	return []byte(page)
}

func replaceTitle(page, title string) string {
	esc := html.EscapeString(title)
	// Header brand text too, not just <title>: the page script only fixes it
	// after /api/state loads, so a custom title flashed the default first.
	page = strings.Replace(page, "<span>LiteProbe 探针</span>", "<span>"+esc+"</span>", 1)
	page = strings.Replace(page, `<span id="site">LiteProbe</span>`, `<span id="site">`+esc+"</span>", 1)
	i := strings.Index(page, "<title>")
	j := strings.Index(page, "</title>")
	if i < 0 || j < i {
		return page
	}
	// Only the index page's default title is the site title; the node page
	// keeps its own <title> until the script sets "<node> - <site>".
	if page[i+7:j] != "LiteProbe 探针" {
		return page
	}
	return page[:i+7] + esc + page[j:]
}

// servePublic serves a public page with guard + customisation.
func (s *Server) servePublic(sub fs.FS, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.pageGuard(w, r) {
			return
		}
		b, err := fs.ReadFile(sub, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		b = s.versionAssets(b)
		b = s.customize(b)
		b = s.injectLang(b)
		if s.hasCustomHTML() {
			w.Header().Set("Content-Security-Policy", cspCustom)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	}
}

// hasCustomHTML reports whether public pages carry custom header/footer HTML.
func (s *Server) hasCustomHTML() bool {
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	return strings.TrimSpace(s.store.D.Settings.HeaderHTML) != "" || strings.TrimSpace(s.store.D.Settings.FooterHTML) != ""
}

// defaultLang is the site's default UI language: zh (default), en or auto.
func (s *Server) defaultLang() string {
	s.store.mu.RLock()
	l := s.store.D.Settings.DefaultLang
	s.store.mu.RUnlock()
	if l != "en" && l != "auto" {
		l = "zh"
	}
	return l
}

// injectLang tells the page script the site's default language (<html data-deflang>).
func (s *Server) injectLang(b []byte) []byte {
	return []byte(strings.Replace(string(b), `<html lang="zh-CN">`, `<html lang="zh-CN" data-deflang="`+s.defaultLang()+`">`, 1))
}

func (s *Server) serveAdminPage(w http.ResponseWriter, r *http.Request, sub fs.FS, ver string) {
	b, err := fs.ReadFile(sub, "admin.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	b = s.injectLang(s.versionAssets(b))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}

// handleManifest serves the PWA manifest with a name in the requested language
// (?lang=zh|en, else the site default).
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	l := r.URL.Query().Get("lang")
	if l != "en" && l != "zh" {
		l = s.defaultLang()
	}
	name := "LiteProbe 探针"
	if l == "en" {
		name = "LiteProbe"
	}
	m := map[string]any{
		"name": name, "short_name": "LiteProbe", "start_url": "/", "scope": "/", "display": "standalone",
		"background_color": "#0b1020", "theme_color": "#0b1020", "lang": map[string]string{"zh": "zh-CN", "en": "en"}[l],
		"icons": []map[string]string{
			{"src": "/icon-192.png", "sizes": "192x192", "type": "image/png"},
			{"src": "/icon-512.png", "sizes": "512x512", "type": "image/png"},
			{"src": "/icon.svg", "sizes": "any", "type": "image/svg+xml", "purpose": "any"},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(m)
}

// localPath builds a same-site redirect target. A path that starts with "//"
// or "/\\" would be read by browsers as another host, so leading slashes and
// backslashes are collapsed to a single "/".
func localPath(path, rawQuery string) string {
	p := "/" + strings.TrimLeft(path, "/\\")
	u := url.URL{Path: p, RawQuery: rawQuery}
	out := u.RequestURI()
	if strings.HasPrefix(out, "//") || strings.HasPrefix(out, "/\\") {
		return "/"
	}
	return out
}
