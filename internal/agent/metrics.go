package agent

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/proto"
)

// Collector reads metrics from procfs (optionally a host /proc mounted into
// a container, e.g. /host/proc) and is cgroup-aware for CPU/memory limits.
type Collector struct {
	mu     sync.Mutex // Collect/HostInfo may run from overlapping sessions
	Proc   string     // procfs root, default /proc
	Root   string     // filesystem root for disk usage, default /
	cgroup bool       // use cgroup CPU numbers (container without host /proc, CPU quota set)
	cgMem  bool       // use cgroup memory numbers (container with a memory limit below host total)

	lastTotal, lastIdle uint64
	lastCgUsage         uint64
	lastCgAt            time.Time
	lastIn, lastOut     uint64
	lastNetAt           time.Time
}

func NewCollector(proc, root string) *Collector {
	if proc == "" {
		proc = "/proc"
	}
	if root == "" {
		root = "/"
	}
	c := &Collector{Proc: proc, Root: root}
	// Inside a container with its own /proc, prefer cgroup limits when they are tighter.
	if proc == "/proc" && inContainer() {
		if lim := cgMemLimit(); lim > 0 && lim < c.memTotalHost() {
			c.cgroup = true
			c.cgMem = true
		}
		if q := cgCPUQuota(); q > 0 {
			c.cgroup = true
		}
	}
	return c
}

func (c *Collector) p(parts ...string) string {
	return filepath.Join(append([]string{c.Proc}, parts...)...)
}

func inContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	b, _ := os.ReadFile("/proc/1/cgroup")
	s := string(b)
	return strings.Contains(s, "docker") || strings.Contains(s, "kubepods") || strings.Contains(s, "containerd") || os.Getenv("container") != ""
}

func readUint(path string) uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	v, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return v
}

// cgMemLimit returns the cgroup memory limit (v2 or v1), 0 if unlimited.
func cgMemLimit() uint64 {
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		s := strings.TrimSpace(string(b))
		if s == "max" {
			return 0
		}
		v, _ := strconv.ParseUint(s, 10, 64)
		return v
	}
	v := readUint("/sys/fs/cgroup/memory/memory.limit_in_bytes")
	if v > 1<<60 {
		return 0
	}
	return v
}

func cgMemUsage() uint64 {
	if v := readUint("/sys/fs/cgroup/memory.current"); v > 0 {
		// subtract inactive file cache like `docker stats`
		return v - cgStat("/sys/fs/cgroup/memory.stat", "inactive_file", v)
	}
	v := readUint("/sys/fs/cgroup/memory/memory.usage_in_bytes")
	return v - cgStat("/sys/fs/cgroup/memory/memory.stat", "total_inactive_file", v)
}

func cgStat(path, key string, max uint64) uint64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), " ")
		if k == key {
			n, _ := strconv.ParseUint(v, 10, 64)
			if n > max {
				return 0
			}
			return n
		}
	}
	return 0
}

// cgCPUQuota returns the CPU limit in cores (e.g. 1.5), 0 if unlimited.
func cgCPUQuota() float64 {
	if b, err := os.ReadFile("/sys/fs/cgroup/cpu.max"); err == nil {
		f := strings.Fields(string(b))
		if len(f) == 2 && f[0] != "max" {
			q, _ := strconv.ParseFloat(f[0], 64)
			p, _ := strconv.ParseFloat(f[1], 64)
			if p > 0 {
				return q / p
			}
		}
		return 0
	}
	q, _ := strconv.ParseFloat(strings.TrimSpace(readStr("/sys/fs/cgroup/cpu/cpu.cfs_quota_us")), 64)
	p, _ := strconv.ParseFloat(strings.TrimSpace(readStr("/sys/fs/cgroup/cpu/cpu.cfs_period_us")), 64)
	if q > 0 && p > 0 {
		return q / p
	}
	return 0
}

// cgCPUUsage returns cumulative CPU time in microseconds.
func cgCPUUsage() uint64 {
	if b, err := os.ReadFile("/sys/fs/cgroup/cpu.stat"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "usage_usec ") {
				v, _ := strconv.ParseUint(strings.TrimPrefix(l, "usage_usec "), 10, 64)
				return v
			}
		}
	}
	return readUint("/sys/fs/cgroup/cpuacct/cpuacct.usage") / 1000
}

func readStr(p string) string { b, _ := os.ReadFile(p); return string(b) }

func (c *Collector) memTotalHost() uint64 {
	m := c.meminfo()
	return m["MemTotal"]
}

func (c *Collector) meminfo() map[string]uint64 {
	out := map[string]uint64{}
	f, err := os.Open(c.p("meminfo"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fs := strings.Fields(v)
		if len(fs) > 0 {
			n, _ := strconv.ParseUint(fs[0], 10, 64)
			out[k] = n * 1024
		}
	}
	return out
}

func (c *Collector) cpuPercent() float64 {
	if c.cgroup {
		now := time.Now()
		u := cgCPUUsage()
		cores := cgCPUQuota()
		if cores <= 0 {
			cores = float64(runtime.NumCPU())
		}
		var pct float64
		if !c.lastCgAt.IsZero() && u >= c.lastCgUsage {
			el := now.Sub(c.lastCgAt).Microseconds()
			if el > 0 {
				pct = float64(u-c.lastCgUsage) / (float64(el) * cores) * 100
			}
		}
		c.lastCgUsage, c.lastCgAt = u, now
		return clamp(pct)
	}
	b, err := os.ReadFile(c.p("stat"))
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(b), "\n")
	fs := strings.Fields(line)
	if len(fs) < 5 {
		return 0
	}
	var total, idle uint64
	for i, f := range fs[1:] {
		v, _ := strconv.ParseUint(f, 10, 64)
		if i >= 8 { // guest/guest_nice are already in user/nice
			break
		}
		total += v
		if i == 3 || i == 4 { // idle + iowait
			idle += v
		}
	}
	pct := cpuPctFromCounters(c.lastTotal, c.lastIdle, total, idle)
	c.lastTotal, c.lastIdle = total, idle
	return clamp(pct)
}

// cpuPctFromCounters computes busy percent between two /proc/stat samples.
// Counter wrap/reset (either counter going backwards, or idle advancing more
// than total) yields 0 for this frame instead of a bogus negative/>100 value
// from unsigned underflow; the next frame uses the new baseline.
func cpuPctFromCounters(lastTotal, lastIdle, total, idle uint64) float64 {
	if lastTotal == 0 || total <= lastTotal || idle < lastIdle {
		return 0
	}
	dt, di := total-lastTotal, idle-lastIdle
	if di > dt {
		return 0
	}
	return float64(dt-di) / float64(dt) * 100
}

func clamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return float64(int(v*10)) / 10
}

// netCounters sums rx/tx bytes over physical-ish interfaces.
func (c *Collector) netCounters() (in, out uint64) {
	f, err := os.Open(c.p("net/dev"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skipIface(name) {
			continue
		}
		fs := strings.Fields(rest)
		if len(fs) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fs[0], 10, 64)
		tx, _ := strconv.ParseUint(fs[8], 10, 64)
		in += rx
		out += tx
	}
	return
}

// skipPrefixes are interfaces whose traffic is not counted. Summing them
// would count the same bytes twice: they are virtual and their packets also
// cross a physical interface (bridges, container veths, tunnels, VPNs) or
// they aggregate physical ones (bond/team) or ride on one (VLANs, PPPoE).
//
// fov* are fanout's veth pairs: their traffic already crosses the physical
// interface, and they are recreated often (counters reset), which used to
// inflate monthly traffic by orders of magnitude (v0.2.5).
var skipPrefixes = []string{
	"lo", "docker", "veth", "br-", "virbr", "cni", "flannel", "kube", "tun", "tap", "wg", "zt", "tailscale", "dummy", "vmbr", "lxc", "cali", "fov",
	"bond", "team", "vlan", "ppp", "ifb", "gre", "gretap", "erspan", "ip6gre", "ip6tnl", "ip_vti", "ip6_vti", "ipip", "sit", "vxlan", "geneve",
	"macvlan", "macvtap", "ipvlan", "nlmon", "vrf", "warp", "nebula", "utun",
}

func skipIface(n string) bool {
	for _, p := range skipPrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	// VLAN sub-interfaces (eth0.100) carry traffic also counted on eth0
	return strings.Contains(n, ".")
}

func (c *Collector) connCount(file string) int {
	b, err := os.ReadFile(c.p("net", file))
	if err != nil {
		return 0
	}
	n := strings.Count(string(b), "\n") - 1
	if n < 0 {
		return 0
	}
	return n
}

var diskFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true, "reiserfs": true, "jfs": true, "bcachefs": true, "vfat": false}

// disk sums real filesystems (deduplicated by device). With a host root
// mounted into a container (Root != "/"), the host's mount table is read from
// Proc/1/mounts and every mount is statted under Root. ZFS datasets share
// their pool's free space, so it is counted once per pool.
func (c *Collector) disk() (total, used uint64) {
	mounts, prefix := readStr("/proc/self/mounts"), ""
	if c.Root != "/" {
		prefix = strings.TrimRight(c.Root, "/")
		mounts = readStr(c.p("1", "mounts"))
	}
	total, used = sumMounts(mounts, func(mp string) (uint64, uint64) { return statfs(prefix + mp) })
	if total == 0 {
		return statfs(c.Root)
	}
	return
}

func sumMounts(mounts string, stat func(string) (uint64, uint64)) (total, used uint64) {
	seen := map[string]bool{}
	poolFree := map[string]uint64{}
	for _, l := range strings.Split(mounts, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !diskFS[f[2]] || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		t, u := stat(unescapeMount(f[1]))
		if t == 0 {
			continue
		}
		if f[2] == "zfs" {
			pool, _, _ := strings.Cut(f[0], "/")
			used += u
			total += u
			if free := t - u; free > poolFree[pool] {
				total += free - poolFree[pool]
				poolFree[pool] = free
			}
			continue
		}
		total += t
		used += u
	}
	return
}

// unescapeMount decodes the octal escapes (\040 for space) used in mounts.
func unescapeMount(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func statfs(p string) (total, used uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return
	}
	total = st.Blocks * uint64(st.Bsize)
	used = (st.Blocks - st.Bfree) * uint64(st.Bsize)
	return
}

func (c *Collector) Collect() *proto.Report {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := &proto.Report{}
	if b, err := os.ReadFile(c.p("uptime")); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 0 {
			v, _ := strconv.ParseFloat(f[0], 64)
			r.Uptime = uint64(v)
		}
	}
	if b, err := os.ReadFile(c.p("loadavg")); err == nil {
		f := strings.Fields(string(b))
		if len(f) >= 4 {
			r.Load1, _ = strconv.ParseFloat(f[0], 64)
			r.Load5, _ = strconv.ParseFloat(f[1], 64)
			r.Load15, _ = strconv.ParseFloat(f[2], 64)
			if _, tot, ok := strings.Cut(f[3], "/"); ok {
				r.Procs, _ = strconv.Atoi(tot)
			}
		}
	}
	r.CPU = c.cpuPercent()
	m := c.meminfo()
	r.MemTotal = m["MemTotal"]
	avail := m["MemAvailable"]
	if avail == 0 {
		avail = m["MemFree"] + m["Buffers"] + m["Cached"]
	}
	if r.MemTotal > avail {
		r.MemUsed = r.MemTotal - avail
	}
	r.SwapTotal = m["SwapTotal"]
	if r.SwapTotal > m["SwapFree"] {
		r.SwapUsed = r.SwapTotal - m["SwapFree"]
	}
	// Only switch memory to cgroup figures when a memory limit is set; with a
	// CPU-only quota, container usage against host total would be inconsistent.
	if c.cgMem {
		if lim := cgMemLimit(); lim > 0 && lim < r.MemTotal {
			r.MemTotal = lim
			r.MemUsed = cgMemUsage()
		}
	}
	r.DiskTotal, r.DiskUsed = c.disk()
	now := time.Now()
	in, out := c.netCounters()
	r.NetInTotal, r.NetOutTotal = in, out
	if !c.lastNetAt.IsZero() {
		el := now.Sub(c.lastNetAt).Seconds()
		if el > 0 && in >= c.lastIn && out >= c.lastOut {
			r.NetInRate = uint64(float64(in-c.lastIn) / el)
			r.NetOutRate = uint64(float64(out-c.lastOut) / el)
		}
	}
	c.lastIn, c.lastOut, c.lastNetAt = in, out, now
	r.TCPConns = c.connCount("tcp") + c.connCount("tcp6")
	r.UDPConns = c.connCount("udp") + c.connCount("udp6")
	return r
}

// HostInfo fills the static part of Hello.
func (c *Collector) HostInfo(h *proto.Hello) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h.Arch = runtime.GOARCH
	h.Hostname, _ = os.Hostname()
	if hn := strings.TrimSpace(readStr(c.p("sys/kernel/hostname"))); hn != "" && c.Proc != "/proc" {
		h.Hostname = hn
	}
	h.MachineID = strings.TrimSpace(readStr("/etc/machine-id"))
	if h.MachineID == "" {
		h.MachineID = strings.TrimSpace(readStr("/var/lib/dbus/machine-id"))
	}
	h.Kernel = strings.TrimSpace(readStr(c.p("sys/kernel/osrelease")))
	h.OS = osName()
	cores := 0
	for _, l := range strings.Split(readStr(c.p("cpuinfo")), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k == "processor" {
			cores++
		}
		if (k == "model name" || k == "Model" || k == "Hardware") && h.CPUModel == "" {
			h.CPUModel = strings.TrimSpace(v)
		}
	}
	if cores == 0 {
		cores = runtime.NumCPU()
	}
	h.CPUCores = cores
	h.Virt = detectVirt()
}

func osName() string {
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		for _, l := range strings.Split(readStr(p), "\n") {
			if strings.HasPrefix(l, "PRETTY_NAME=") {
				return strings.Trim(strings.TrimPrefix(l, "PRETTY_NAME="), `"`)
			}
		}
	}
	return "Linux"
}

func detectVirt() string {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "docker"
	}
	env := readStr("/proc/1/environ")
	if strings.Contains(env, "container=lxc") {
		return "lxc"
	}
	if _, err := os.Stat("/proc/vz"); err == nil {
		if _, err := os.Stat("/proc/bc"); err != nil {
			return "openvz"
		}
	}
	vendor := strings.ToLower(readStr("/sys/class/dmi/id/sys_vendor") + readStr("/sys/class/dmi/id/product_name"))
	for k, v := range map[string]string{"kvm": "kvm", "qemu": "kvm", "vmware": "vmware", "virtualbox": "virtualbox", "microsoft": "hyperv", "xen": "xen", "amazon": "kvm", "google": "kvm", "alibaba": "kvm", "tencent": "kvm"} {
		if strings.Contains(vendor, k) {
			return v
		}
	}
	if strings.Contains(readStr("/proc/cpuinfo"), "hypervisor") {
		return "vm"
	}
	return "dedicated"
}
