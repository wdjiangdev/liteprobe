package agent

import "testing"

func TestSumMountsZFSPool(t *testing.T) {
	m := "tank/a /a zfs rw 0 0\ntank/b /b zfs rw 0 0\n/dev/sda1 / ext4 rw 0 0\n/dev/sda1 /x ext4 rw 0 0\noverlay /o overlay rw 0 0\n"
	st := map[string][2]uint64{"/a": {110, 10}, "/b": {120, 20}, "/": {500, 100}}
	tot, used := sumMounts(m, func(p string) (uint64, uint64) { v := st[p]; return v[0], v[1] })
	// pool: used 30 + free 100 once = 130; ext4 500/100
	if tot != 630 || used != 130 {
		t.Fatalf("got %d/%d", tot, used)
	}
}
