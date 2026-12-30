// Package proto defines the JSON messages exchanged between server and agent
// over the /ws/agent WebSocket. Every frame is an Envelope {"t": type, "d": data}.
package proto

import "encoding/json"

// Message types.
const (
	// agent -> server
	TypeHello      = "hello"    // Hello, first frame
	TypeReport     = "report"   // Report, every 1–2s
	TypeTaskResult = "taskres"  // []TaskResult (service checks / ping tasks)
	TypeTraceRes   = "traceres" // TraceResult
	TypeInfo       = "info"     // Hello without token: host info / public IP changed
	TypePing       = "ping"     // app-level heartbeat, agent -> server (see Welcome.Heartbeat)
	// server -> agent
	TypeWelcome = "welcome" // Welcome, reply to hello
	TypePong    = "pong"    // app-level heartbeat reply, server -> agent
	TypeConfig  = "config"  // AgentConfig, pushed on change (live apply)
	TypeTrace   = "trace"   // TraceRequest
	TypeUpdate  = "update"  // UpdateInfo, self-update instruction
	TypeError   = "error"   // string
)

type Envelope struct {
	T string          `json:"t"`
	D json.RawMessage `json:"d,omitempty"`
}

func Encode(t string, v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{T: t, D: b})
}

// Hello is sent by the agent right after connecting.
// Token is either a node token or a group registration token.
type Hello struct {
	Token     string `json:"token"`
	Version   string `json:"version"`
	Hostname  string `json:"hostname"`
	MachineID string `json:"machine_id"`
	OS        string `json:"os"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	CPUModel  string `json:"cpu_model"`
	CPUCores  int    `json:"cpu_cores"`
	Virt      string `json:"virt"`
	IPv4      string `json:"ipv4,omitempty"` // public addresses detected by the agent
	IPv6      string `json:"ipv6,omitempty"`
	// Name (optional, --name) names a newly registered node. Together with
	// ClaimCode it claims a pending imported node with that exact name.
	Name string `json:"name,omitempty"`
	// ClaimCode (optional, --claim-code) is the one-time code shown in the
	// admin panel for a pending node; name claiming requires it, so a
	// registration-token holder cannot claim a pending node by name alone.
	ClaimCode string `json:"claim_code,omitempty"`
}

// Welcome tells the agent its node id; NodeToken is set when the agent
// registered with a group token and must persist the new per-node token.
type Welcome struct {
	NodeID    string `json:"node_id"`
	NodeToken string `json:"node_token,omitempty"`
	Name      string `json:"name"`
	// Heartbeat marks a server that answers TypePing with TypePong. The
	// agent only enforces its app-level heartbeat timeout when set, so a
	// new agent against an old server is never falsely disconnected.
	Heartbeat bool `json:"heartbeat,omitempty"`
}

// Target is one latency probe target.
type Target struct {
	Key      string `json:"key"` // "ct","cu","cm" or task-specific
	Name     string `json:"name"`
	Host     string `json:"host"`     // host or IP
	Port     int    `json:"port"`     // TCP port (tcp mode)
	Method   string `json:"method"`   // "tcp" (default) | "icmp"
	Interval int    `json:"interval"` // seconds
}

// ServiceCheck is a HTTP(S)/TCP check an agent runs on behalf of the server.
type ServiceCheck struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // http | tcp
	Target   string `json:"target"`
	Interval int    `json:"interval"`
	Timeout  int    `json:"timeout"`
	Keyword  string `json:"keyword,omitempty"`
	Insecure bool   `json:"insecure,omitempty"`
	// NoFollow keeps the old behaviour: a 3xx answer is healthy and is not followed.
	NoFollow bool `json:"no_follow,omitempty"`
}

// PingTask is a node-to-node / arbitrary latency task assigned to an agent.
type PingTask struct {
	ID     string `json:"id"`
	Target Target `json:"target"`
}

// AgentConfig is everything the agent should be doing; pushed whenever it
// changes so the agent applies it live without restarting.
type AgentConfig struct {
	ReportInterval int            `json:"report_interval"` // seconds
	Nets           []Target       `json:"nets"`            // ct/cu/cm
	Services       []ServiceCheck `json:"services"`
	PingTasks      []PingTask     `json:"ping_tasks"`
}

// NetStat is the rolling result for one latency target.
type NetStat struct {
	Key  string  `json:"key"`
	Ms   float64 `json:"ms"`   // last successful RTT in ms (-1 if last failed)
	Avg  float64 `json:"avg"`  // average over window
	Loss float64 `json:"loss"` // percent over last ~100 probes
	Seq  uint64  `json:"seq"`  // increments on every probe
	// Err is why the last probe failed ("dns", "timeout", "refused",
	// "unreachable", "error"); empty when it succeeded or from older agents.
	Err string `json:"err,omitempty"`
}

// Report is the periodic metrics frame.
type Report struct {
	Uptime      uint64    `json:"uptime"`
	Load1       float64   `json:"load1"`
	Load5       float64   `json:"load5"`
	Load15      float64   `json:"load15"`
	CPU         float64   `json:"cpu"` // percent
	MemTotal    uint64    `json:"mem_total"`
	MemUsed     uint64    `json:"mem_used"`
	SwapTotal   uint64    `json:"swap_total"`
	SwapUsed    uint64    `json:"swap_used"`
	DiskTotal   uint64    `json:"disk_total"`
	DiskUsed    uint64    `json:"disk_used"`
	NetInRate   uint64    `json:"net_in_rate"`  // bytes/s
	NetOutRate  uint64    `json:"net_out_rate"` // bytes/s
	NetInTotal  uint64    `json:"net_in_total"` // raw counters since boot
	NetOutTotal uint64    `json:"net_out_total"`
	TCPConns    int       `json:"tcp"`
	UDPConns    int       `json:"udp"`
	Procs       int       `json:"procs"`
	Nets        []NetStat `json:"nets"`
}

// TaskResult carries one service-check or ping-task sample.
type TaskResult struct {
	Kind       string  `json:"kind"` // "svc" | "ping"
	ID         string  `json:"id"`
	OK         bool    `json:"ok"`
	Ms         float64 `json:"ms"`
	Loss       float64 `json:"loss,omitempty"`
	Code       int     `json:"code,omitempty"`
	Err        string  `json:"err,omitempty"`         // svc: error text; ping: reason code (dns/timeout/refused/unreachable/error)
	CertExpiry int64   `json:"cert_expiry,omitempty"` // unix seconds
	At         int64   `json:"at"`
}

type TraceRequest struct {
	ID     string `json:"id"`
	Target string `json:"target"`
	MaxHop int    `json:"max_hop"`
}

type Hop struct {
	TTL  int     `json:"ttl"`
	Addr string  `json:"addr"`
	Ms   float64 `json:"ms"`
}

type TraceResult struct {
	ID     string `json:"id"`
	Target string `json:"target"`
	Method string `json:"method"`
	Hops   []Hop  `json:"hops"`
	Raw    string `json:"raw,omitempty"`
	Err    string `json:"err,omitempty"`
	Done   bool   `json:"done"`
}

type UpdateInfo struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}
