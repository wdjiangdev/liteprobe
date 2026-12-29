package agent

import (
	"os"
	"path/filepath"
	"testing"
)

// fake procfs to verify parsing independent of the host.
func TestCollectorFakeProc(t *testing.T) {
	d := t.TempDir()
	w := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, p)), 0755)
		os.WriteFile(filepath.Join(d, p), []byte(s), 0644)
	}
	w("uptime", "3600.5 100.0\n")
	w("loadavg", "0.50 0.40 0.30 2/345 999\n")
	w("stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	w("meminfo", "MemTotal:       2000 kB\nMemFree:         500 kB\nMemAvailable:   1000 kB\nSwapTotal: 100 kB\nSwapFree: 50 kB\n")
	w("net/dev", "Inter-|\n face |\n    lo: 999 0 0 0 0 0 0 0 999 0 0 0 0 0 0 0\n  eth0: 1000 0 0 0 0 0 0 0 2000 0 0 0 0 0 0 0\ndocker0: 5 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0\n  fov1: 700 0 0 0 0 0 0 0 900 0 0 0 0 0 0 0\n bond0: 1000 0 0 0 0 0 0 0 2000 0 0 0 0 0 0 0\neth0.10: 30 0 0 0 0 0 0 0 30 0 0 0 0 0 0 0\n  ppp0: 40 0 0 0 0 0 0 0 40 0 0 0 0 0 0 0\n")
	w("net/tcp", "header\na\nb\n")
	c := &Collector{Proc: d, Root: "/"}
	c.Collect()
	w("stat", "cpu  150 0 150 900 0 0 0 0 0 0\n") // +100 busy, +100 idle → 50%
	r := c.Collect()
	if r.Uptime != 3600 || r.Load1 != 0.5 || r.Procs != 345 {
		t.Fatalf("uptime/load: %+v", r)
	}
	if r.CPU != 50 {
		t.Fatalf("cpu = %v", r.CPU)
	}
	if r.MemTotal != 2000*1024 || r.MemUsed != 1000*1024 || r.SwapUsed != 50*1024 {
		t.Fatalf("mem: %d %d", r.MemTotal, r.MemUsed)
	}
	if r.NetInTotal != 1000 || r.NetOutTotal != 2000 {
		t.Fatalf("net (lo/docker/fov/bond/vlan/ppp must be skipped): %d %d", r.NetInTotal, r.NetOutTotal)
	}
	if r.TCPConns != 2 {
		t.Fatalf("tcp conns: %d", r.TCPConns)
	}
}

func TestSkipVirtualIfaces(t *testing.T) {
	for _, n := range []string{"lo", "docker0", "veth1a2b", "fov12", "bond0", "team0", "vlan100", "eth0.100", "ppp0", "tun0", "wg0", "ifb0", "gre0", "sit0", "vxlan.calico", "macvlan0", "br-abc"} {
		if !skipIface(n) {
			t.Errorf("%s should be skipped", n)
		}
	}
	for _, n := range []string{"eth0", "ens3", "enp1s0", "eno1", "venet0", "wlan0", "ib0", "eth1"} {
		if skipIface(n) {
			t.Errorf("%s should be counted", n)
		}
	}
}
