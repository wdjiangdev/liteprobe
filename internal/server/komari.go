package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 从 komari 迁移：读取 komari 公开接口 GET <面板>/api/nodes（或粘贴的同格式 JSON），
// 可选再粘贴 komari 后台的客户端列表 JSON（含 IP），映射成 LiteProbe 节点。
// 导入的节点处于「待接入」状态，Agent 用注册令牌连上时按公网 IP（或 --name）认领。

// KomariNode is one entry of komari's /api/nodes (and admin client list).
type KomariNode struct {
	UUID             string  `json:"uuid"`
	Name             string  `json:"name"`
	CPUName          string  `json:"cpu_name"`
	Virtualization   string  `json:"virtualization"`
	Arch             string  `json:"arch"`
	CPUCores         float64 `json:"cpu_cores"`
	OS               string  `json:"os"`
	Region           string  `json:"region"`
	MemTotal         float64 `json:"mem_total"`
	DiskTotal        float64 `json:"disk_total"`
	Weight           float64 `json:"weight"`
	Price            float64 `json:"price"`
	BillingCycle     float64 `json:"billing_cycle"`
	Currency         string  `json:"currency"`
	ExpiredAt        *string `json:"expired_at"`
	Group            string  `json:"group"`
	Tags             string  `json:"tags"`
	PublicRemark     string  `json:"public_remark"`
	Hidden           bool    `json:"hidden"`
	TrafficLimit     float64 `json:"traffic_limit"`
	TrafficLimitType string  `json:"traffic_limit_type"`
	IPv4             string  `json:"ipv4"`
	IPv6             string  `json:"ipv6"`
}

// ParseKomariList accepts {"status":..,"data":[...]} or a bare array.
func ParseKomariList(b []byte) ([]KomariNode, error) {
	b = []byte(strings.TrimSpace(string(b)))
	if len(b) == 0 {
		return nil, nil
	}
	var list []KomariNode
	if b[0] == '[' {
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, fmt.Errorf("JSON 解析失败：%v", err)
		}
		return list, nil
	}
	var wrap struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return nil, fmt.Errorf("JSON 解析失败：%v", err)
	}
	if len(wrap.Data) == 0 || wrap.Data[0] != '[' {
		return nil, errors.New("JSON 里没有节点列表（需要 komari /api/nodes 的返回内容）")
	}
	if err := json.Unmarshal(wrap.Data, &list); err != nil {
		return nil, fmt.Errorf("JSON 解析失败：%v", err)
	}
	return list, nil
}

// ImportItem is one node in the import preview (and the import request).
type ImportItem struct {
	UUID         string   `json:"uuid"`
	Name         string   `json:"name"`
	Group        string   `json:"group"`
	Region       string   `json:"region,omitempty"`
	Country      string   `json:"country"`
	Price        float64  `json:"price"`
	Currency     string   `json:"currency"`
	Cycle        string   `json:"cycle"`
	Expire       string   `json:"expire"`
	LongTerm     bool     `json:"long_term,omitempty"`
	Tags         string   `json:"tags"`
	PublicRemark string   `json:"public_remark"`
	Sort         int      `json:"sort"`
	Hidden       bool     `json:"hidden"`
	QuotaGB      float64  `json:"quota_gb"`
	Mode         string   `json:"mode"`
	OS           string   `json:"os,omitempty"`
	Arch         string   `json:"arch,omitempty"`
	Virt         string   `json:"virt,omitempty"`
	CPUModel     string   `json:"cpu_model,omitempty"`
	CPUCores     int      `json:"cpu_cores,omitempty"`
	IPs          []string `json:"ips,omitempty"`
	Skip         bool     `json:"skip,omitempty"`
	DupID        string   `json:"dup_id,omitempty"`
	DupName      string   `json:"dup_name,omitempty"`
	DupReason    string   `json:"dup_reason,omitempty"` // uuid | ip | name
	Warnings     []string `json:"warnings,omitempty"`
}

// RegionToCountry turns a flag emoji (🇭🇰) or a two-letter code into an ISO code.
func RegionToCountry(r string) string {
	r = strings.TrimSpace(r)
	var out []rune
	for _, c := range r {
		if c >= 0x1F1E6 && c <= 0x1F1FF {
			out = append(out, 'A'+(c-0x1F1E6))
		}
	}
	if len(out) == 2 {
		return string(out)
	}
	if len(r) == 2 && isAlpha(r) {
		return strings.ToUpper(r)
	}
	return ""
}

func isAlpha(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// KomariCycle maps komari billing_cycle (days, -1 = 一次性) using the same
// ranges as komari's own UI. Unknown values return "".
func KomariCycle(days int) string {
	switch {
	case days == -1:
		return "一次性"
	case days >= 27 && days <= 32:
		return "月"
	case days >= 87 && days <= 95:
		return "季"
	case days >= 175 && days <= 185:
		return "半年"
	case days >= 360 && days <= 370:
		return "年"
	case days >= 720 && days <= 750:
		return "两年"
	case days >= 1080 && days <= 1150:
		return "三年"
	case days >= 1800 && days <= 1850:
		return "五年"
	}
	return ""
}

var currencySymbols = map[string]string{
	"$": "USD", "US$": "USD", "¥": "CNY", "￥": "CNY", "RMB": "CNY", "€": "EUR", "£": "GBP", "HK$": "HKD",
	"JP¥": "JPY", "円": "JPY", "NT$": "TWD", "S$": "SGD", "₩": "KRW", "C$": "CAD", "CA$": "CAD",
	"A$": "AUD", "AU$": "AUD", "₽": "RUB", "₹": "INR", "CHF": "CHF",
}

var knownCurrency = map[string]bool{"CNY": true, "USD": true, "EUR": true, "HKD": true, "JPY": true, "GBP": true, "TWD": true,
	"SGD": true, "KRW": true, "CAD": true, "AUD": true, "RUB": true, "INR": true, "CHF": true}

// KomariCurrency maps a komari currency symbol to an ISO code ("" when unknown).
func KomariCurrency(c string) string {
	c = strings.TrimSpace(c)
	if v, ok := currencySymbols[c]; ok {
		return v
	}
	if u := strings.ToUpper(c); knownCurrency[u] {
		return u
	}
	return ""
}

var dateRe = regexp.MustCompile(`(\d{4})-(\d{2})-(\d{2})`)

// KomariExpire converts expired_at to YYYY-MM-DD in loc. Years ≥ 2200 mean
// "长期" (komari's way to say no expiry): returns "", true.
func KomariExpire(v *string, loc *time.Location) (date string, longTerm bool) {
	if v == nil || strings.TrimSpace(*v) == "" {
		return "", false
	}
	s := strings.TrimSpace(*v)
	var t time.Time
	var err error
	for _, f := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err = time.Parse(f, s); err == nil {
			break
		}
	}
	if err == nil {
		if t.IsZero() || t.Year() <= 1 {
			return "", false
		}
		t = t.In(loc)
	} else if m := dateRe.FindStringSubmatch(s); m != nil {
		t, err = time.ParseInLocation("2006-01-02", m[0], loc)
		if err != nil {
			return "", false
		}
	} else {
		return "", false
	}
	if t.Year() >= 2200 {
		return "", true
	}
	if t.Year() < 1971 {
		return "", false
	}
	return t.Format("2006-01-02"), false
}

// KomariMode maps traffic_limit_type to our metering mode.
func KomariMode(t string) (mode string, exact bool) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "sum":
		return "sum", true
	case "max", "":
		return "max", true
	case "up":
		return "out", true
	case "down":
		return "in", true
	}
	return "max", false // "min" has no equivalent
}

// normIPs parses, canonicalises and de-duplicates public IP strings.
func normIPs(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range list {
		for _, p := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '，' }) {
			p = strings.Trim(strings.TrimSpace(p), "[]")
			if i := strings.IndexByte(p, '/'); i > 0 {
				p = p[:i]
			}
			ip := net.ParseIP(p)
			if ip == nil {
				continue
			}
			k := ip.String()
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// MapKomari converts komari nodes to preview items. clients (optional) supply IPs
// by uuid or name. zeroFree: komari price 0 ("未设置") is imported as 免费 (-1).
func MapKomari(nodes, clients []KomariNode, loc *time.Location, zeroFree bool) []ImportItem {
	ipsBy := map[string][]string{}
	for _, c := range clients {
		ips := normIPs([]string{c.IPv4, c.IPv6})
		if len(ips) == 0 {
			continue
		}
		if c.UUID != "" {
			ipsBy["u:"+c.UUID] = ips
		}
		if c.Name != "" {
			ipsBy["n:"+strings.TrimSpace(c.Name)] = ips
		}
	}
	var out []ImportItem
	for _, k := range nodes {
		name := strings.TrimSpace(k.Name)
		if name == "" {
			continue
		}
		it := ImportItem{UUID: k.UUID, Name: clip(name, 100), Group: strings.TrimSpace(k.Group), Region: k.Region,
			Country: RegionToCountry(k.Region), Tags: clip(strings.TrimSpace(k.Tags), 300), PublicRemark: clip(k.PublicRemark, 300),
			Sort: int(k.Weight), Hidden: k.Hidden, OS: k.OS, Arch: k.Arch, Virt: k.Virtualization, CPUModel: k.CPUName, CPUCores: int(k.CPUCores)}
		if it.Group == "" {
			it.Group = "默认"
		}
		if it.Country == "" && strings.TrimSpace(k.Region) != "" {
			it.Warnings = append(it.Warnings, "地区「"+k.Region+"」无法识别，请手动填写国家代码")
		}
		// price: -1 免费；0 在 komari 里是「未设置」
		switch {
		case k.Price < 0:
			it.Price = -1
		case k.Price == 0 && zeroFree:
			it.Price = -1
		default:
			it.Price = math.Round(k.Price*100) / 100
		}
		it.Currency = KomariCurrency(k.Currency)
		if it.Currency == "" {
			if strings.TrimSpace(k.Currency) != "" && it.Price > 0 {
				it.Warnings = append(it.Warnings, "币种「"+k.Currency+"」无法识别，按 USD 导入")
			}
			it.Currency = "USD"
		}
		cyc := int(k.BillingCycle)
		it.Cycle = KomariCycle(cyc)
		if it.Cycle == "" && cyc > 0 && it.Price > 0 {
			it.Warnings = append(it.Warnings, fmt.Sprintf("计费周期 %d 天没有对应选项，未设置周期", cyc))
		}
		it.Expire, it.LongTerm = KomariExpire(k.ExpiredAt, loc)
		if k.TrafficLimit > 0 {
			it.QuotaGB = math.Round(k.TrafficLimit/(1<<30)*100) / 100
		}
		var exact bool
		it.Mode, exact = KomariMode(k.TrafficLimitType)
		if !exact && k.TrafficLimit > 0 {
			it.Warnings = append(it.Warnings, "流量计量「"+k.TrafficLimitType+"」不支持，按「取大」导入")
		}
		if ips := ipsBy["u:"+k.UUID]; len(ips) > 0 {
			it.IPs = ips
		} else if ips := ipsBy["n:"+name]; len(ips) > 0 {
			it.IPs = ips
		} else {
			it.IPs = normIPs([]string{k.IPv4, k.IPv6})
		}
		out = append(out, it)
	}
	return out
}

// findDup returns an existing node this item duplicates. Caller holds store lock.
func (s *Store) findDup(it *ImportItem) (*Node, string) { return findDupIn(s.D.Nodes, it) }

// findDupIn checks one item against a node list. Matches are by komari uuid,
// then a shared public IP, then the same name.
func findDupIn(nodes []*Node, it *ImportItem) (*Node, string) {
	if it.UUID != "" {
		for _, n := range nodes {
			if n.KomariUUID == it.UUID {
				return n, "uuid"
			}
		}
	}
	if len(it.IPs) > 0 {
		for _, n := range nodes {
			for _, ip := range it.IPs {
				if ip == n.Info.IPv4 || ip == n.Info.IPv6 || contains(n.ClaimIPs, ip) {
					return n, "ip"
				}
			}
		}
	}
	key := strings.ToLower(strings.TrimSpace(it.Name))
	for _, n := range nodes {
		if strings.ToLower(strings.TrimSpace(n.Name)) == key {
			return n, "name"
		}
	}
	return nil, ""
}

type komariReq struct {
	URL         string       `json:"url"`
	NodesJSON   string       `json:"nodes_json"`
	ClientsJSON string       `json:"clients_json"`
	ZeroFree    *bool        `json:"zero_free"`
	Items       []ImportItem `json:"items"`
	Dup         string       `json:"dup"` // skip | merge
}

var komariClient = &http.Client{Timeout: 20 * time.Second}

// fetchKomari reads <url>/api/nodes.
func fetchKomari(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("请填写 komari 面板地址，如 https://komari.example.com")
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/api/nodes") + "/api/nodes"
	u.RawQuery, u.Fragment = "", ""
	req, _ := http.NewRequest("GET", u.String(), nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LiteProbe-Import")
	resp, err := komariClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法访问 komari：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("komari 返回 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

func (s *Server) komariItems(req komariReq) ([]ImportItem, error) {
	var body []byte
	var err error
	if strings.TrimSpace(req.NodesJSON) != "" {
		body = []byte(req.NodesJSON)
	} else {
		if body, err = fetchKomari(req.URL); err != nil {
			return nil, err
		}
	}
	nodes, err := ParseKomariList(body)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, errors.New("komari 没有返回任何节点")
	}
	var clients []KomariNode
	if strings.TrimSpace(req.ClientsJSON) != "" {
		if clients, err = ParseKomariList([]byte(req.ClientsJSON)); err != nil {
			return nil, fmt.Errorf("客户端列表：%v", err)
		}
	}
	zeroFree := req.ZeroFree == nil || *req.ZeroFree
	return MapKomari(nodes, clients, s.loc, zeroFree), nil
}

func (s *Server) handleKomariPreview(w http.ResponseWriter, r *http.Request) {
	var req komariReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	items, err := s.komariItems(req)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.store.mu.RLock()
	for i := range items {
		if n, why := s.store.findDup(&items[i]); n != nil {
			items[i].DupID, items[i].DupName, items[i].DupReason = n.ID, n.Name, why
		}
	}
	s.store.mu.RUnlock()
	withIP := 0
	for _, it := range items {
		if len(it.IPs) > 0 {
			withIP++
		}
	}
	writeJSON(w, map[string]any{"ok": true, "items": items, "with_ip": withIP})
}

var isoCC = regexp.MustCompile(`^[A-Z]{2}$`)
var isoDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// sanitizeItem re-validates an item coming back from the browser.
func sanitizeItem(it *ImportItem) bool {
	it.Name = clip(strings.TrimSpace(it.Name), 100)
	if it.Name == "" {
		return false
	}
	it.Group = clip(strings.TrimSpace(it.Group), 50)
	if it.Group == "" {
		it.Group = "默认"
	}
	it.Country = strings.ToUpper(strings.TrimSpace(it.Country))
	if !isoCC.MatchString(it.Country) {
		it.Country = ""
	}
	it.Cycle = NormCycle(it.Cycle)
	if _, ok := cycleMonths[it.Cycle]; !ok && it.Cycle != "一次性" {
		it.Cycle = ""
	}
	if !isoDate.MatchString(it.Expire) {
		it.Expire = ""
	}
	if !knownCurrency[it.Currency] {
		it.Currency = "USD"
	}
	switch it.Mode {
	case "in", "out", "max", "sum":
	default:
		it.Mode = "sum"
	}
	if it.QuotaGB < 0 || math.IsNaN(it.QuotaGB) {
		it.QuotaGB = 0
	}
	if math.IsNaN(it.Price) || it.Price < -1 {
		it.Price = 0
	}
	it.Tags, it.PublicRemark = clip(it.Tags, 300), clip(it.PublicRemark, 300)
	it.OS, it.Arch, it.Virt, it.CPUModel = clip(it.OS, 100), clip(it.Arch, 20), clip(it.Virt, 30), clip(it.CPUModel, 100)
	it.IPs = normIPs(it.IPs)
	it.UUID = clip(it.UUID, 64)
	return true
}

func applyItem(n *Node, it *ImportItem, groupID string) {
	n.GroupID = groupID
	if it.Country != "" {
		n.Country = it.Country
	}
	n.Price, n.Currency, n.Cycle, n.Expire = it.Price, it.Currency, it.Cycle, it.Expire
	n.Tags, n.PublicRemark, n.Sort, n.Hidden = it.Tags, it.PublicRemark, it.Sort, it.Hidden
	n.QuotaGB, n.Mode = it.QuotaGB, it.Mode
	if it.UUID != "" {
		n.KomariUUID = it.UUID
	}
	n.ClaimIPs = normIPs(append(append([]string{}, n.ClaimIPs...), it.IPs...))
}

// ImportResult summarises an import.
type ImportResult struct {
	Created       int `json:"created"`
	Merged        int `json:"merged"`
	Skipped       int `json:"skipped"`
	GroupsCreated int `json:"groups_created"`
}

// ImportItems creates pending nodes (or merges into duplicates).
func (s *Server) ImportItems(items []ImportItem, dup string) ImportResult {
	var res ImportResult
	s.store.mu.Lock()
	groupByName := func(name string) string {
		for _, g := range s.store.D.Groups {
			if g.Name == name {
				return g.ID
			}
		}
		g := &Group{ID: NewID(), Name: name, RegToken: RandHex(16), Sort: len(s.store.D.Groups)}
		s.store.D.Groups = append(s.store.D.Groups, g)
		res.GroupsCreated++
		return g.ID
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Sort < items[j].Sort })
	// Only nodes that existed before this import count as duplicates: two komari
	// entries may share a public IPv4 (NAT boxes) and are still different machines.
	existing := append([]*Node(nil), s.store.D.Nodes...)
	seenUUID := map[string]bool{}
	for i := range items {
		it := &items[i]
		if it.Skip || !sanitizeItem(it) || (it.UUID != "" && seenUUID[it.UUID]) {
			res.Skipped++
			continue
		}
		if it.UUID != "" {
			seenUUID[it.UUID] = true
		}
		if n, _ := findDupIn(existing, it); n != nil {
			if dup == "merge" {
				applyItem(n, it, groupByName(it.Group))
				res.Merged++
			} else {
				res.Skipped++
			}
			continue
		}
		n := &Node{ID: NewID(), Name: it.Name, Token: RandHex(16), ResetDay: 1, Pending: true,
			Info: NodeInfo{OS: it.OS, Arch: it.Arch, Virt: it.Virt, CPUModel: it.CPUModel, CPUCores: it.CPUCores}}
		applyItem(n, it, groupByName(it.Group))
		s.store.D.Nodes = append(s.store.D.Nodes, n)
		res.Created++
	}
	s.store.mu.Unlock()
	s.store.Save()
	return res
}

func (s *Server) handleKomariImport(w http.ResponseWriter, r *http.Request) {
	var req komariReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	items := req.Items
	if len(items) == 0 { // no edited preview: map directly
		var err error
		if items, err = s.komariItems(req); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
	}
	if len(items) > 2000 {
		httpErr(w, 400, "节点太多")
		return
	}
	res := s.ImportItems(items, req.Dup)
	writeJSON(w, map[string]any{"ok": true, "result": res})
}
