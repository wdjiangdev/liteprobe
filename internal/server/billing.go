package server

import (
	"math"
	"strings"
	"time"
)

// 账单周期：后台存中文简称（月/季/半年/年/两年/三年/五年/一次性），
// 也接受带「付」的写法；旧数据里的「永久」视为一次性。
var cycleMonths = map[string]int{
	"月": 1, "季": 3, "半年": 6, "年": 12, "两年": 24, "三年": 36, "五年": 60,
}

// NormCycle 把周期写法统一成后台下拉框使用的简称；未知写法原样返回。
func NormCycle(c string) string {
	c = strings.TrimSpace(c)
	c = strings.TrimSuffix(c, "付")
	switch c {
	case "永久", "一次性", "一次":
		return "一次性"
	case "月度", "每月":
		return "月"
	case "季度":
		return "季"
	case "年度", "每年":
		return "年"
	}
	return c
}

// CycleMonths 返回周期对应的月数；一次性/未知周期返回 0。
func CycleMonths(c string) int { return cycleMonths[NormCycle(c)] }

// avgMonthDays 是一个月的平均天数（365.25/12），按天折算剩余价值用。
const avgMonthDays = 365.25 / 12

// RemainValue 按剩余天数折算剩余价值：价格 × 剩余天数 ÷ 周期天数。
// 预付多个周期（剩余天数超过一个周期）时按比例超过价格，已过期为 0。
// 免费（价格 ≤ 0）、一次性、未知周期或无到期日时 ok 为 false。
func RemainValue(price float64, cycle string, daysLeft int) (v float64, ok bool) {
	m := CycleMonths(cycle)
	if price <= 0 || m == 0 || daysLeft == -9999 {
		return 0, false
	}
	if daysLeft < 0 {
		daysLeft = 0
	}
	v = price * float64(daysLeft) / (float64(m) * avgMonthDays)
	return math.Round(v*100) / 100, true
}

// daysLeftAt 是 daysLeft 的纯函数版本（便于测试）：到期日 00:00 与今天 00:00 相差的整天数。
func daysLeftAt(expire string, now time.Time, loc *time.Location) int {
	if expire == "" {
		return -9999
	}
	t, err := time.ParseInLocation("2006-01-02", expire, loc)
	if err != nil {
		return -9999
	}
	n := now.In(loc)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	return int(math.Round(t.Sub(today).Hours() / 24))
}
