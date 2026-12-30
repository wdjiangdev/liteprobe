package server

import (
	"strings"
)

// Server-side language support.
//
// API errors keep their Chinese message in "error" (older clients and scripts
// read it) and add a stable "code" (plus "detail" for messages that carry a
// dynamic part); the web UI translates by code.
//
// Notifications follow AlertSettings.Lang ("zh" default, or "en"): event
// titles/messages, {{kind}}/{{state}} and the default body template.

// L picks the text for a notification language.
func L(lang, zh, en string) string {
	if lang == "en" {
		return en
	}
	return zh
}

// NormLang returns "zh" or "en" (anything else is zh).
func NormLang(l string) string {
	if strings.ToLower(strings.TrimSpace(l)) == "en" {
		return "en"
	}
	return "zh"
}

const DefaultBodyTplEn = "{{message}}\nTime: {{time}}"

// DefaultBodyFor returns the default body template of a language.
func DefaultBodyFor(lang string) string { return L(lang, DefaultBodyTpl, DefaultBodyTplEn) }

// bodyTplFor swaps an untouched default template for the language's default,
// so switching the notification language changes the stock text too.
func bodyTplFor(lang, tpl string) string {
	if tpl == "" || tpl == DefaultBodyTpl || tpl == DefaultBodyTplEn {
		return DefaultBodyFor(lang)
	}
	return tpl
}

var stateNamesEn = map[string]string{"firing": "Alert", "repeat": "Still alerting", "resolved": "Recovered"}

var kindNamesEn = map[string]string{"offline": "Online/offline", "cpu": "CPU", "mem": "Memory", "disk": "Disk", "loss": "Packet loss", "latency": "Latency",
	"traffic": "Traffic", "renew": "Renewal", "service": "Service", "ssl": "Certificate", "test": "Test"}

func kindName(lang, k string) string {
	if lang == "en" {
		return kindNamesEn[k]
	}
	return KINDNames[k]
}

func stateName(lang, s string) string {
	if lang == "en" {
		return stateNamesEn[s]
	}
	return stateNames[s]
}

// eventTitle is the stock title of an event state.
func eventTitle(lang, state string) string {
	switch state {
	case "firing":
		return L(lang, "🔴 告警", "🔴 Alert")
	case "repeat":
		return L(lang, "🔁 持续告警", "🔁 Still alerting")
	case "resolved":
		return L(lang, "🟢 恢复", "🟢 Recovered")
	}
	return ""
}

// ---------- API error codes ----------

var errCodes = map[string]string{
	"节点不存在":          "node_not_found",
	"未登录":            "unauthorized",
	"bad request":    "bad_request",
	"token required": "token_required",
	"私有站点：设置公开 API Token 后才能访问 /api/v1": "private_api",
	"私有站点，请登录或使用分享链接":                   "private_site",
	"不存在":                             "not_found",
	"名称不能为空":                          "name_required",
	"至少保留一个分组":                        "keep_one_group",
	"名称和目标不能为空":                       "name_target_required",
	"HTTP 目标需以 http:// 或 https:// 开头": "http_target_scheme",
	"请填写名称、来源节点和目标":                   "ping_fields_required",
	"目标只能是域名或 IP":                     "trace_target_invalid",
	"节点不在线":                           "node_offline",
	"请选择节点":                           "select_nodes",
	"分组不存在":                           "group_not_found",
	"未知操作":                            "unknown_op",
	"缺少排序数据":                          "order_missing",
	"数据过多":                            "too_much_data",
	"尝试次数过多，请 10 分钟后再试":               "too_many_attempts",
	"密码错误":                            "wrong_password",
	"原密码错误":                           "wrong_old_password",
	"新密码至少 8 位":                       "password_too_short",
	"请先生成密钥":                          "totp_setup_first",
	"验证码不正确，请检查手机时间后重试":               "totp_invalid",
	"请输入两步验证码":                        "totp_required",
	"验证码错误":                           "totp_wrong",
	"不是有效的备份文件（需要 LiteProbe 导出的 .tar.gz）": "backup_invalid",
	"备份元信息损坏":          "backup_meta_corrupt",
	"备份里没有 data.json":  "backup_no_data",
	"data.json 内容为空":   "backup_data_empty",
	"没有可用的通知渠道":        "no_channel",
	"备份文件条目过多":         "backup_too_many_entries",
	"备份文件过大":           "backup_too_large",
	errPasswordTooLong: "password_too_long",
}

// errPrefixes map messages with a dynamic tail ("前缀：详情") to a code + detail.
var errPrefixes = []struct{ prefix, code string }{
	{"备份文件损坏：", "backup_corrupt"},
	{"备份文件过大：", "backup_too_large"},
	{"data.json 无法解析：", "backup_data_invalid"},
	{"history.gob 无法解析：", "backup_hist_invalid"},
	{"保留旧数据失败：", "backup_keep_failed"},
	{"保留旧历史失败：", "backup_keep_hist_failed"},
	{"不是 LiteProbe 备份文件", "backup_not_liteprobe"},
}

// errCode returns the stable code (and dynamic detail) of an API error message.
func errCode(msg string) (code, detail string) {
	if c, ok := errCodes[msg]; ok {
		return c, ""
	}
	for _, p := range errPrefixes {
		if strings.HasPrefix(msg, p.prefix) {
			return p.code, strings.TrimSpace(strings.TrimPrefix(msg, p.prefix))
		}
	}
	return "", ""
}

// ErrCodeList lists every code the server can send (used by the i18n test).
func ErrCodeList() []string {
	var out []string
	for _, c := range errCodes {
		out = append(out, c)
	}
	for _, p := range errPrefixes {
		out = append(out, p.code)
	}
	return out
}
