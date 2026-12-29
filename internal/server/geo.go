package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "embed"
)

// ---------- country lookup ----------

// geoProvider resolves an IP to an ISO 3166-1 alpha-2 code ("" when unknown).
type geoProvider func(ip string) string

func jsonField(u, field string) string {
	resp, err := httpClient.Get(u)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var v map[string]any
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&v) != nil {
		return ""
	}
	if st, ok := v["status"].(string); ok && st != "success" {
		return ""
	}
	s, _ := v[field].(string)
	return s
}

// geoProviders are tried in order; all of them accept IPv4 and IPv6.
var geoProviders = []geoProvider{
	func(ip string) string {
		return jsonField("http://ip-api.com/json/"+url.PathEscape(ip)+"?fields=status,countryCode", "countryCode")
	},
	func(ip string) string { return jsonField("https://api.country.is/"+url.PathEscape(ip), "country") },
	func(ip string) string {
		resp, err := httpClient.Get("https://ipinfo.io/" + url.PathEscape(ip) + "/country")
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 16))
		if resp.StatusCode != 200 {
			return ""
		}
		return strings.TrimSpace(string(b))
	},
}

var ccRe = regexp.MustCompile(`^[A-Z]{2}$`)

// geoAddr picks the address to look up: the agent-detected public IPv4, then
// IPv6, then the connection's source address when it is public.
func geoAddr(info NodeInfo, remote string) string {
	for _, a := range []string{info.IPv4, info.IPv6, remote} {
		if ip := net.ParseIP(a); ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast() {
			return ip.String()
		}
	}
	return ""
}

var geoBusy sync.Map // node id -> struct{}: one lookup per node at a time

// geoFails is a negative cache: node+IP -> failure count and next retry
// time, so a dead provider (or an unresolvable IP) is not hammered by the
// 2-minute retry loop and every reconnect.
type geoFailState struct {
	fails int
	next  time.Time
}

var geoFails sync.Map
var geoFailN atomic.Int64

const geoFailMaxEntries = 4096

// geoBackoff is the wait after the n-th consecutive failure: 2m doubling,
// capped at 1h.
func geoBackoff(fails int) time.Duration {
	if fails < 1 {
		fails = 1
	}
	d := 2 * time.Minute << min(fails-1, 5)
	if d > time.Hour {
		d = time.Hour
	}
	return d
}

func geoFailKey(s *Server, nodeID, ip string) string {
	return fmt.Sprintf("%p/%s/%s", s, nodeID, ip)
}

// lookupCountry resolves a public IP to an ISO country code using free public
// endpoints and stores it as the node's detected country. A manual override
// (Node.Country) still wins when displayed. Disable in settings if unwanted.
func (s *Server) lookupCountry(nodeID, ip string) {
	if ip == "" {
		return
	}
	key := fmt.Sprintf("%p/%s", s, nodeID)
	if _, busy := geoBusy.LoadOrStore(key, struct{}{}); busy {
		return
	}
	defer geoBusy.Delete(key)
	// Bounded loop instead of recursion: if the node's address keeps
	// changing mid-lookup, follow it at most a few times per call; the
	// periodic retry picks up anything left over.
	for attempt := 0; attempt < 3; attempt++ {
		fk := geoFailKey(s, nodeID, ip)
		if v, ok := geoFails.Load(fk); ok && time.Now().Before(v.(geoFailState).next) {
			return // negative cache: still backing off for this IP
		}
		cc := ""
		for _, p := range geoProviders {
			if c := strings.ToUpper(strings.TrimSpace(p(ip))); ccRe.MatchString(c) {
				cc = c
				break
			}
		}
		if cc != "" {
			if _, loaded := geoFails.LoadAndDelete(fk); loaded {
				geoFailN.Add(-1)
			}
		} else {
			fails := 1
			if v, ok := geoFails.Load(fk); ok {
				fails = v.(geoFailState).fails + 1
			} else if geoFailN.Add(1) > geoFailMaxEntries {
				geoFails.Range(func(k, _ any) bool { geoFails.Delete(k); return true })
				geoFailN.Store(1)
			}
			geoFails.Store(fk, geoFailState{fails: fails, next: time.Now().Add(geoBackoff(fails))})
		}
		// persisted by the periodic save (every minute); no extra goroutine writing
		// the data file here. The node's address may have changed while the lookup
		// ran: only write when it still matches, otherwise look the new one up.
		s.store.mu.Lock()
		again := ""
		if n := s.store.node(nodeID); n != nil {
			if cur := geoAddr(n.Info, ""); cur != "" && cur != ip {
				again = cur
			} else if cc != "" {
				n.Info.Country = cc
			}
		}
		s.store.mu.Unlock()
		if again == "" {
			return
		}
		ip = again
	}
}

// retryGeo looks up online nodes that still have no detected country (e.g. the
// first lookup failed or the data file was rebuilt). Called every 2 minutes.
func (s *Server) retryGeo() {
	type job struct{ id, ip string }
	var jobs []job
	s.store.mu.RLock()
	if !s.store.D.Settings.NoGeo {
		for _, n := range s.store.D.Nodes {
			if n.Info.Country == "" {
				jobs = append(jobs, job{n.ID, geoAddr(n.Info, "")})
			}
		}
	}
	s.store.mu.RUnlock()
	for _, j := range jobs {
		if j.ip != "" && s.nodeOnline(j.id) {
			go s.lookupCountry(j.id, j.ip)
		}
	}
}

// ---------- flags ----------

// flags.json.gz maps lowercase ISO codes to the inner SVG markup (viewBox 0 0 36 36)
// of Twemoji flags (CC-BY 4.0, https://github.com/jdecked/twemoji), with path
// coordinates rounded to keep the binary small. Served as images so flags also
// render on Windows, which has no flag emoji.
//
//go:embed flags.json.gz
var flagsGz []byte

var (
	flagsOnce sync.Once
	flagsMap  map[string]string
)

func flagSVG(cc string) (string, bool) {
	flagsOnce.Do(func() {
		flagsMap = map[string]string{}
		if zr, err := gzip.NewReader(bytes.NewReader(flagsGz)); err == nil {
			json.NewDecoder(zr).Decode(&flagsMap)
		}
	})
	v, ok := flagsMap[strings.ToLower(cc)]
	return v, ok
}

func (s *Server) handleFlag(w http.ResponseWriter, r *http.Request) {
	cc := strings.TrimSuffix(strings.ToLower(r.PathValue("file")), ".svg")
	inner, ok := flagSVG(cc)
	if !ok {
		// neutral placeholder for unknown / unset regions
		inner = `<rect y="5" width="36" height="26" rx="4" fill="#CBD5E1"/><path d="M12 11v15M12 11h12l-2.5 3.5L24 18H12" stroke="#64748B" stroke-width="2" fill="none" stroke-linejoin="round"/>`
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=604800")
	io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 36">`+inner+`</svg>`)
}

// ---------- public tags ----------

var tagColors = map[string]bool{"red": true, "orange": true, "yellow": true, "green": true, "teal": true,
	"blue": true, "indigo": true, "purple": true, "pink": true, "gray": true}

var tagRe = regexp.MustCompile(`^(.*?)\s*<([a-zA-Z]+)>$`)

// ParseTags splits "长期;500 Mbps<red>，免费/月<green>" into tags. Separators are
// ; ， , ； and newlines; an optional trailing <color> picks a palette color.
func ParseTags(s string) []TagView {
	var out []TagView
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '；' || r == ',' || r == '，' || r == '\n' }) {
		p = strings.TrimSpace(p)
		t := TagView{Text: p}
		if m := tagRe.FindStringSubmatch(p); m != nil && tagColors[strings.ToLower(m[2])] {
			t = TagView{Text: strings.TrimSpace(m[1]), Color: strings.ToLower(m[2])}
		}
		if t.Text != "" && len(out) < 12 {
			out = append(out, t)
		}
	}
	return out
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
