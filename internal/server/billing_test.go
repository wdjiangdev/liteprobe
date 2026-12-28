package server

import (
	"testing"
	"time"
)

func TestRemainValue(t *testing.T) {
	cases := []struct {
		price float64
		cycle string
		days  int
		want  float64
		ok    bool
	}{
		{29.90, "月", 12, 11.79, true},  // 29.90 × 12 / 30.44
		{29.90, "月付", 12, 11.79, true}, // 带「付」的写法
		{752, "五年", 900, 370.6, true},  // 预付五年：752 × 900 / 1826.25
		{120, "年", 0, 0, true},         // 今天到期
		{120, "年", -3, 0, true},        // 已过期
		{10, "年", 730, 19.99, true},    // 剩余超过一个周期
		{49.99, "一次性", 100, 0, false},  // 一次性不折算
		{49.99, "永久", 100, 0, false},
		{-1, "月", 10, 0, false}, // 免费
		{0, "月", 10, 0, false},
		{10, "火星年", 10, 0, false},  // 未知周期
		{10, "月", -9999, 0, false}, // 无到期日
	}
	for _, c := range cases {
		got, ok := RemainValue(c.price, c.cycle, c.days)
		if ok != c.ok || got != c.want {
			t.Errorf("RemainValue(%v,%q,%d) = %v,%v; want %v,%v", c.price, c.cycle, c.days, got, ok, c.want, c.ok)
		}
	}
}

func TestNormCycleAndMonths(t *testing.T) {
	for in, want := range map[string]int{"月": 1, "季付": 3, "半年": 6, "年付": 12, "两年": 24, "三年付": 36, "五年": 60, "一次性": 0, "永久": 0, "": 0} {
		if got := CycleMonths(in); got != want {
			t.Errorf("CycleMonths(%q) = %d; want %d", in, got, want)
		}
	}
	if NormCycle("永久") != "一次性" || NormCycle("季付") != "季" {
		t.Error("NormCycle")
	}
}

func TestDaysLeftAt(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 28, 23, 30, 0, 0, loc)
	if d := daysLeftAt("2027-01-09", now, loc); d != 12 {
		t.Errorf("days = %d; want 12", d)
	}
	if d := daysLeftAt("2026-12-28", now, loc); d != 0 {
		t.Errorf("today = %d; want 0", d)
	}
	if d := daysLeftAt("2026-12-25", now, loc); d != -3 {
		t.Errorf("expired = %d; want -3", d)
	}
	if d := daysLeftAt("", now, loc); d != -9999 {
		t.Errorf("empty = %d", d)
	}
}
