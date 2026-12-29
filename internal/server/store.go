package server

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/fsutil"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// NetTarget is a configurable three-network probe target.
type NetTarget struct {
	Key      string `json:"key"` // ct | cu | cm
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Method   string `json:"method"`   // tcp | icmp
	Interval int    `json:"interval"` // seconds
}

func (t NetTarget) proto() proto.Target {
	return proto.Target{Key: t.Key, Name: t.Name, Host: t.Host, Port: t.Port, Method: t.Method, Interval: t.Interval}
}

// DefaultNets: Guangdong CT/CU/CM IPv4 endpoints (port 80) used by
// ServerStatus-Rust; reachable from most overseas VPS.
func DefaultNets() []NetTarget {
	return []NetTarget{
		{Key: "ct", Name: "电信", Host: "gd-ct-v4.ip.zstaticcdn.com", Port: 80, Method: "tcp", Interval: 3},
		{Key: "cu", Name: "联通", Host: "gd-cu-v4.ip.zstaticcdn.com", Port: 80, Method: "tcp", Interval: 3},
		{Key: "cm", Name: "移动", Host: "gd-cm-v4.ip.zstaticcdn.com", Port: 80, Method: "tcp", Interval: 3},
	}
}

type AlertSettings struct {
	Enabled       bool    `json:"enabled"`
	TelegramToken string  `json:"telegram_token"`
	TelegramChat  string  `json:"telegram_chat"`
	WebhookURL    string  `json:"webhook_url"`
	OfflineSec    int     `json:"offline_sec"`
	CPU           float64 `json:"cpu"`  // percent, 0 = off
	Mem           float64 `json:"mem"`  // percent
	Disk          float64 `json:"disk"` // percent
	ResMinutes    int     `json:"res_minutes"`
	Loss          float64 `json:"loss"`    // percent
	Latency       float64 `json:"latency"` // ms
	NetMinutes    int     `json:"net_minutes"`
	TrafficPct    float64 `json:"traffic_pct"`
	RenewDays     int     `json:"renew_days"`
	SSLDays       int     `json:"ssl_days"`
	CooldownMin   int     `json:"cooldown_min"` // repeat interval while still firing, 0 = never
	// v0.2.1: per-event rules, multiple channels, message templates.
	// The flat thresholds above are legacy and migrated into Rules on load.
	Rules    map[string]*AlertRule `json:"rules"`
	Channels []*Channel            `json:"channels"`
	TitleTpl string                `json:"title_tpl"`
	Lang     string                `json:"lang"` // notification language: zh (default) | en
	BodyTpl  string                `json:"body_tpl"`
}

type Settings struct {
	AdminHash      string      `json:"admin_hash"`
	SessionSecret  string      `json:"session_secret"`
	SiteTitle      string      `json:"site_title"`
	DefaultLang    string      `json:"default_lang"` // zh (default) | en | auto (follow the browser)
	BaseURL        string      `json:"base_url"`     // public URL used in install commands; empty = from request
	Timezone       string      `json:"timezone"`
	ReportInterval int         `json:"report_interval"`
	Nets           []NetTarget `json:"nets"`
	APIToken       string      `json:"api_token"` // optional token for /api/v1
	AutoUpdate     bool        `json:"auto_update"`
	// BestMaxLoss is the loss (%) below which a node counts for the dashboard's
	// best carrier lines; 0 = default (10).
	BestMaxLoss float64 `json:"best_max_loss"`
	// NoGeo disables the automatic country lookup. Inverted (zero value = on) so
	// that a reset or hand-rebuilt data.json still gets flags automatically.
	NoGeo bool          `json:"no_geo"`
	Alert AlertSettings `json:"alert"`
	// RegToken is the global registration token: one install command for every
	// machine. New machines land in the first group; a machine whose public IP
	// (or --name) matches a pending imported node claims that node instead.
	RegToken string `json:"reg_token"`
	// local daily backup into <data>/backups
	AutoBackup       bool `json:"auto_backup"`
	AutoBackupKeep   int  `json:"auto_backup_keep"`    // keep newest N, default 7
	AutoBackupNoHist bool `json:"auto_backup_no_hist"` // exclude history.gob
	// site
	SiteDesc   string   `json:"site_desc"`
	Favicon    string   `json:"favicon"`     // URL of a custom favicon
	HeaderHTML string   `json:"header_html"` // injected after <body> on public pages
	FooterHTML string   `json:"footer_html"` // injected before </body> on public pages
	Private    bool     `json:"private"`     // public pages and API require login or a share link
	Shares     []*Share `json:"shares"`
	// history retention (days)
	HistFineDays   int `json:"hist_fine_days"`   // 1-minute points, 1..3
	HistCoarseDays int `json:"hist_coarse_days"` // 15-minute points, 7..180
	// account security
	TOTPSecret  string   `json:"totp_secret,omitempty"`
	TOTPBackup  []string `json:"totp_backup,omitempty"` // sha256 of unused backup codes
	TOTPLastUse int64    `json:"totp_last_use,omitempty"`
}

// Share is a temporary read-only link to a private site.
type Share struct {
	Token   string `json:"token"`
	Name    string `json:"name"`
	Expires int64  `json:"expires"` // unix, 0 = never
	Created int64  `json:"created"`
}

// Session is one admin login. ID is sha256(cookie value).
type Session struct {
	ID       string `json:"id"`
	Created  int64  `json:"created"`
	LastSeen int64  `json:"last_seen"`
	Expires  int64  `json:"expires"`
	IP       string `json:"ip"`
	UA       string `json:"ua"`
}

type Group struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RegToken string `json:"reg_token"`
	Sort     int    `json:"sort"`
}

// NodeInfo is reported by the agent and persisted.
type NodeInfo struct {
	Hostname  string `json:"hostname"`
	MachineID string `json:"machine_id"`
	OS        string `json:"os"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	CPUModel  string `json:"cpu_model"`
	CPUCores  int    `json:"cpu_cores"`
	Virt      string `json:"virt"`
	IPv4      string `json:"ipv4"`
	IPv6      string `json:"ipv6"`
	Country   string `json:"country"`
	Version   string `json:"version"`
	LastSeen  int64  `json:"last_seen"`
}

type Node struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Token        string      `json:"token"`
	GroupID      string      `json:"group_id"`
	Hidden       bool        `json:"hidden"`
	Sort         int         `json:"sort"`
	Country      string      `json:"country"` // manual override (ISO code)
	Mute         bool        `json:"mute"`
	NoUpdate     bool        `json:"no_update"`
	NetsOverride []NetTarget `json:"nets_override,omitempty"`
	// billing
	ResetDay int     `json:"reset_day"` // 1..31, 0 = 1
	QuotaGB  float64 `json:"quota_gb"`
	Mode     string  `json:"mode"`   // in | out | max | sum
	Expire   string  `json:"expire"` // YYYY-MM-DD
	Price    float64 `json:"price"`
	Currency string  `json:"currency"`
	Cycle    string  `json:"cycle"`
	Labels   string  `json:"labels"`
	// homepage remarks: Tags is a public tag list ("长期;500 Mbps<red>"),
	// PublicRemark a short public note, Remark is admin-only and never public.
	Tags         string   `json:"tags"`
	PublicRemark string   `json:"public_remark"`
	Remark       string   `json:"remark"`
	Info         NodeInfo `json:"info"`
	Traffic      Traffic  `json:"traffic"`
	// Pending marks a node no agent has claimed yet (待接入). KomariUUID is
	// kept only so data from v0.2.0/v0.2.1 imports round-trips. ClaimIPs are the known public addresses an agent may
	// claim it by; admin-only, never in public output.
	Pending    bool     `json:"pending,omitempty"`
	KomariUUID string   `json:"komari_uuid,omitempty"`
	ClaimIPs   []string `json:"claim_ips,omitempty"`
	// ClaimCode is the one-time code an agent must present (--claim-code)
	// to claim this pending node by name. Admin-only, cleared on claim.
	ClaimCode string `json:"claim_code,omitempty"`
	// OfflineGrace overrides the offline rule threshold (seconds), 0 = rule default.
	OfflineGrace int `json:"offline_grace,omitempty"`
	// AutoRenew advances Expire by one billing cycle once it has passed.
	AutoRenew bool `json:"auto_renew,omitempty"`
	// NoNets turns off the three-network (carrier) latency probes for this node
	// (不测三网), e.g. behind WARP or home broadband where they mean nothing.
	NoNets bool `json:"no_nets,omitempty"`
}

type Service struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"` // http | tcp
	Target   string   `json:"target"`
	Interval int      `json:"interval"`
	Timeout  int      `json:"timeout"`
	Keyword  string   `json:"keyword"`
	Insecure bool     `json:"insecure"`
	NoFollow bool     `json:"no_follow,omitempty"` // do not follow redirects (3xx counts as up)
	Runners  []string `json:"runners"`             // "server" and/or node ids
	Public   bool     `json:"public"`
}

type PingTask struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Sources    []string `json:"sources"`     // node ids
	TargetNode string   `json:"target_node"` // node id (uses its IPv4) or empty
	Host       string   `json:"host"`
	Port       int      `json:"port"`
	Method     string   `json:"method"`
	Interval   int      `json:"interval"`
	Public     bool     `json:"public"`
	Dash       bool     `json:"dash,omitempty"` // also ranked on the admin dashboard's line card (off by default)
}

type Data struct {
	Settings  Settings    `json:"settings"`
	Groups    []*Group    `json:"groups"`
	Nodes     []*Node     `json:"nodes"`
	Services  []*Service  `json:"services"`
	PingTasks []*PingTask `json:"ping_tasks"`
	Sessions  []*Session  `json:"sessions"`
}

// Store guards Data and persists it as one JSON file.
type Store struct {
	mu     sync.RWMutex
	saveMu sync.Mutex // serializes Save (and the restore swap) so snapshots land in order
	path   string
	D      Data
	// recovered is set when LoadStore fell back to path+".bak"; the first
	// Save then preserves .bak instead of rotating the corrupt file over it.
	recovered bool
	// savedHash is the hash of the bytes last written by Save (guarded by
	// saveMu). A Save whose marshaled content is identical is skipped, so
	// the 60s periodic save only touches disk when something actually
	// changed (traffic/LastSeen updates change the bytes and still save).
	savedHash [32]byte
	hasSaved  bool
}

// NewID returns a random 64-bit hex id. Use Store.newNodeID / uniqueID where
// a collision with an existing id must be ruled out.
func NewID() string { return RandHex(8) }

// uniqueID returns a NewID not reported as taken.
func uniqueID(taken func(string) bool) string {
	for {
		if id := NewID(); !taken(id) {
			return id
		}
	}
}

// newNodeID returns an id no node uses. Caller holds the write lock.
func (s *Store) newNodeID() string {
	return uniqueID(func(id string) bool { return s.node(id) != nil })
}

func RandHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func LoadStore(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.loadFile(path); err != nil {
		if os.IsNotExist(err) && !exists(path+".bak") {
			// fresh install
		} else if berr := s.loadFile(path + ".bak"); berr == nil {
			s.recovered = true
			log.Printf("数据文件 %s 损坏或缺失（%v），已从备份 %s.bak 恢复", path, err, path)
		} else if !os.IsNotExist(err) {
			// keep the broken file for inspection and start fresh rather than crash-looping
			aside := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
			_ = os.Rename(path, aside)
			s.D = Data{}
			log.Printf("警告：数据文件 %s 损坏（%v）且无可用备份，已移到 %s 并以空配置启动；请用 `liteprobe passwd` 重设管理员密码", path, err, aside)
		}
	}
	for _, f := range s.D.Sanitize() {
		log.Printf("数据修复：%s", f)
	}
	st := &s.D.Settings
	if st.SessionSecret == "" {
		st.SessionSecret = RandHex(32)
	}
	if st.SiteTitle == "" {
		st.SiteTitle = "LiteProbe 探针"
	}
	if st.Timezone == "" {
		st.Timezone = "Asia/Shanghai"
	}
	if st.ReportInterval <= 0 {
		st.ReportInterval = 2
	}
	if len(st.Nets) == 0 {
		st.Nets = DefaultNets()
	}
	if st.RegToken == "" {
		st.RegToken = RandHex(16)
	}
	if st.AutoBackupKeep <= 0 {
		st.AutoBackupKeep = 7
	}
	a := &st.Alert
	if a.OfflineSec == 0 && a.Rules == nil {
		*a = AlertSettings{CooldownMin: 60}
	}
	MigrateAlert(a)
	if st.HistFineDays < 1 || st.HistFineDays > 3 {
		st.HistFineDays = 1
	}
	if st.HistCoarseDays < 7 || st.HistCoarseDays > 180 {
		st.HistCoarseDays = 30
	}
	if len(s.D.Groups) == 0 {
		s.D.Groups = []*Group{{ID: "default", Name: "默认", RegToken: RandHex(16)}}
	}
	return s, nil
}

// Save writes atomically. Caller must not hold the write lock or saveMu.
// Saves are serialized: without this, concurrent saves (periodic loop vs
// login/registration/admin writes) could interleave on disk or land out
// of order, silently rolling back newer state.
func (s *Store) Save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.RLock()
	b, err := json.MarshalIndent(&s.D, "", "  ")
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	h := sha256.Sum256(b)
	if s.hasSaved && !s.recovered && h == s.savedHash {
		return nil // unchanged since the last write: skip the disk write
	}
	var werr error
	if s.recovered {
		werr = fsutil.WriteAtomicPreserveBak(s.path, b, 0600)
		if werr == nil {
			s.recovered = false
		}
	} else {
		werr = fsutil.WriteAtomic(s.path, b, 0600)
	}
	if werr == nil {
		s.savedHash, s.hasSaved = h, true
	}
	return werr
}

// invalidateSaved forgets the last-written hash, forcing the next Save to
// write even if the content matches what this process wrote before. Used
// after a backup restore replaced the file on disk behind Save's back.
func (s *Store) invalidateSaved() {
	s.saveMu.Lock()
	s.hasSaved = false
	s.saveMu.Unlock()
}

// saveLogged saves and logs failures instead of swallowing them: a full
// disk must not leave the admin believing a change was persisted.
func (s *Server) saveLogged() {
	if err := s.store.Save(); err != nil {
		log.Printf("保存数据失败：%v", err)
	}
}

func (s *Store) loadFile(p string) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return fmt.Errorf("文件为空")
	}
	if trimmed[0] != '{' {
		// "null" unmarshals into a zero Data without error; starting from
		// that empty config would silently wipe nodes/settings and the
		// first Save would destroy the .bak. Treat it as corrupt.
		return fmt.Errorf("文件内容不是 JSON 对象")
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		return err
	}
	s.D = d
	return nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (s *Store) node(id string) *Node {
	for _, n := range s.D.Nodes {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func (s *Store) group(id string) *Group {
	for _, g := range s.D.Groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

func (s *Store) nodeByToken(tok string) *Node {
	for _, n := range s.D.Nodes {
		if n.Token == tok {
			return n
		}
	}
	return nil
}

func (s *Store) groupByRegToken(tok string) *Group {
	if tok != "" && tok == s.D.Settings.RegToken && len(s.D.Groups) > 0 {
		return s.D.Groups[0]
	}
	for _, g := range s.D.Groups {
		if g.RegToken != "" && g.RegToken == tok {
			return g
		}
	}
	return nil
}

// netsFor returns the three-network targets the node probes (none with NoNets).
func (s *Store) netsFor(n *Node) []NetTarget {
	if n.NoNets {
		return nil
	}
	if len(n.NetsOverride) > 0 {
		return n.NetsOverride
	}
	return s.D.Settings.Nets
}

// DefaultBestMaxLoss is the dashboard best-lines loss threshold (%) when unset.
const DefaultBestMaxLoss = 10

// BestLossThreshold is the effective best-lines loss threshold in percent.
func (st *Settings) BestLossThreshold() float64 {
	if st.BestMaxLoss <= 0 || st.BestMaxLoss > 100 {
		return DefaultBestMaxLoss
	}
	return st.BestMaxLoss
}
