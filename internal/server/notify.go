package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Channel is one notification destination.
//
//	telegram: Token + Chat
//	webhook:  URL (POST JSON {event,title,text})
//	bark:     URL (server, default https://api.day.app) + Token (device key)
//	wecom / dingtalk / feishu: URL (group robot webhook), Secret (optional signing secret for dingtalk/feishu)
//	smtp:     Host, Port, User, Pass, From, To (comma separated), TLS: ssl | starttls | none
type Channel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	URL     string `json:"url,omitempty"`
	Token   string `json:"token,omitempty"`
	Chat    string `json:"chat,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	Pass    string `json:"pass,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	TLS     string `json:"tls,omitempty"`
}

var channelTypes = map[string]bool{"telegram": true, "webhook": true, "bark": true, "wecom": true, "dingtalk": true, "feishu": true, "smtp": true}

const (
	DefaultTitleTpl = "{{title}} · {{site}}"
	DefaultBodyTpl  = "{{message}}\n时间：{{time}}"
)

var stateNames = map[string]string{"firing": "告警", "repeat": "持续告警", "resolved": "恢复"}

// RenderTemplate fills {{var}} placeholders.
func RenderTemplate(tpl string, e Event, site string, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	r := strings.NewReplacer(
		"{{title}}", e.Title, "{{message}}", e.Message, "{{node}}", e.NodeName, "{{kind}}", kindName(e.Lang, e.Kind),
		"{{state}}", stateName(e.Lang, e.State), "{{site}}", site,
		"{{time}}", time.Unix(e.Time, 0).In(loc).Format("2006-01-02 15:04:05"))
	return r.Replace(tpl)
}

// KINDNames are the Chinese labels of event kinds.
var KINDNames = map[string]string{"offline": "上下线", "cpu": "CPU", "mem": "内存", "disk": "硬盘", "loss": "丢包", "latency": "延迟",
	"traffic": "流量", "renew": "到期", "service": "服务", "ssl": "证书", "test": "测试"}

// truncateRunes caps s at max runes (UTF-8 safe), marking the cut with ….
// Notification channels reject or silently drop over-long messages
// (Telegram 4096 chars, WeCom ~2048 bytes), and a template gone wrong must
// not produce a megabyte payload.
func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max < 1 {
		return ""
	}
	return string(r[:max-1]) + "…"
}

const (
	maxNotifyTitle = 500
	maxNotifyBody  = 4000
	maxWecomBytes  = 2040
)

// notifyRetryWaits are the delays before each delivery attempt (a var so
// tests can shrink them).
var notifyRetryWaits = []time.Duration{0, 30 * time.Second, 2 * time.Minute}

// maxNotifyConcurrent caps how many deliveries run at once, so an alert
// storm (many nodes going down together) cannot open unbounded outbound
// connections. A slot is held only while sending, not during retry waits.
const maxNotifyConcurrent = 8

var notifySem = make(chan struct{}, maxNotifyConcurrent)

// sendChannelFn is the per-channel sender (swapped in tests).
var sendChannelFn = sendChannel

// notifyRetry delivers with retries: alert state already advanced when the
// event was produced, so a transient channel failure must not lose it. Only
// the channels that failed are retried (no duplicates on the ones that
// worked); nothing is retried when no channel is configured; and a firing /
// repeat notice is dropped once its alert has meanwhile recovered.
func (s *Server) notifyRetry(as AlertSettings, e Event) {
	var only map[string]bool // nil = every channel of the event
	for i, wait := range notifyRetryWaits {
		if wait > 0 {
			time.Sleep(wait)
		}
		if i > 0 && (e.State == "firing" || e.State == "repeat") && s.alert != nil && !s.alert.IsFiring(e.Key) {
			log.Printf("notify %s: alert recovered before retry; not re-sending %s", e.Key, e.State)
			return
		}
		notifySem <- struct{}{} // bounded concurrent deliveries; extra events wait their turn, none dropped
		failed, sent, err := s.notifyChannels(as, e, only)
		<-notifySem
		if err == nil || sent == 0 {
			return
		}
		if i == len(notifyRetryWaits)-1 {
			log.Printf("notify %s: giving up after retries: %v", e.Key, err)
			return
		}
		only = map[string]bool{}
		for _, id := range failed {
			only[id] = true
		}
	}
}

// notify delivers an event to its channels (all enabled ones when none listed).
func (s *Server) notify(as AlertSettings, e Event) error {
	_, _, err := s.notifyChannels(as, e, nil)
	return err
}

// notifyChannels sends to the event's enabled channels, restricted to the ids
// in only when it is non-nil. It returns the ids that failed and how many
// channels were attempted.
func (s *Server) notifyChannels(as AlertSettings, e Event, only map[string]bool) (failed []string, sent int, err error) {
	s.store.mu.RLock()
	site := s.store.D.Settings.SiteTitle
	s.store.mu.RUnlock()
	title := truncateRunes(RenderTemplate(as.TitleTpl, e, site, s.tz()), maxNotifyTitle)
	if e.Lang == "" {
		e.Lang = NormLang(as.Lang)
	}
	body := truncateRunes(RenderTemplate(bodyTplFor(e.Lang, as.BodyTpl), e, site, s.tz()), maxNotifyBody)
	var errs []string
	for _, ch := range as.Channels {
		if !ch.Enabled || (len(e.Channels) > 0 && !contains(e.Channels, ch.ID)) || (only != nil && !only[ch.ID]) {
			continue
		}
		sent++
		if err := sendChannelFn(ch, e, title, body); err != nil {
			errs = append(errs, ch.Name+": "+err.Error())
			failed = append(failed, ch.ID)
		}
	}
	if sent == 0 {
		errs = append(errs, L(e.Lang, "没有可用的通知渠道", "no notification channel available"))
	}
	if len(errs) > 0 {
		log.Printf("notify %s: %s", e.Key, strings.Join(errs, "; "))
		return failed, sent, errors.New(strings.Join(errs, "; "))
	}
	return nil, sent, nil
}

// truncateBytes caps s at max bytes without splitting a UTF-8 sequence,
// marking the cut with … (3 bytes, counted in max).
func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const ell = "…"
	if max < len(ell) {
		return ""
	}
	cut := max - len(ell)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ell
}

func postJSON(u string, v any) error {
	b, _ := json.Marshal(v)
	resp, err := httpClient.Post(u, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(rb)))
	}
	// robots answer 200 with an error code in the body
	var r struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		Code    *int   `json:"code"`
		Msg     string `json:"msg"`
	}
	if json.Unmarshal(rb, &r) == nil {
		if r.ErrCode != nil && *r.ErrCode != 0 {
			return fmt.Errorf("errcode %d %s", *r.ErrCode, r.ErrMsg)
		}
		if r.Code != nil && *r.Code != 0 && *r.Code != 200 {
			return fmt.Errorf("code %d %s", *r.Code, r.Msg)
		}
	}
	return nil
}

func hmacB64(key, msg string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}

func sendChannel(ch *Channel, e Event, title, body string) error {
	title = truncateRunes(title, maxNotifyTitle)
	body = truncateRunes(body, maxNotifyBody)
	text := truncateRunes(title+"\n"+body, maxNotifyBody)
	if ch.Type == "wecom" {
		text = truncateBytes(text, maxWecomBytes) // WeCom robot text content cap is 2048 bytes (UTF-8)
	}
	switch ch.Type {
	case "telegram":
		if ch.Token == "" || ch.Chat == "" {
			return errors.New(L(e.Lang, "缺少 Bot Token 或 Chat ID", "missing Bot Token or Chat ID"))
		}
		form := url.Values{"chat_id": {ch.Chat}, "text": {text}, "disable_web_page_preview": {"true"}}
		resp, err := httpClient.PostForm("https://api.telegram.org/bot"+ch.Token+"/sendMessage", form)
		if err != nil {
			return errors.New(strings.ReplaceAll(err.Error(), ch.Token, "***"))
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
			return fmt.Errorf("HTTP %d %s", resp.StatusCode, b)
		}
		return nil
	case "webhook":
		if ch.URL == "" {
			return errors.New(L(e.Lang, "缺少 URL", "missing URL"))
		}
		return postJSON(ch.URL, map[string]any{"event": e, "title": title, "text": body})
	case "bark":
		if ch.Token == "" {
			return errors.New(L(e.Lang, "缺少 Device Key", "missing Device Key"))
		}
		base := strings.TrimRight(firstNonEmpty(ch.URL, "https://api.day.app"), "/")
		return postJSON(base+"/push", map[string]any{"device_key": ch.Token, "title": title, "body": body, "group": "LiteProbe"})
	case "wecom":
		if ch.URL == "" {
			return errors.New(L(e.Lang, "缺少 Webhook 地址", "missing webhook URL"))
		}
		return postJSON(ch.URL, map[string]any{"msgtype": "text", "text": map[string]string{"content": text}})
	case "dingtalk":
		if ch.URL == "" {
			return errors.New(L(e.Lang, "缺少 Webhook 地址", "missing webhook URL"))
		}
		u := ch.URL
		if ch.Secret != "" {
			ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
			sep := "?"
			if strings.Contains(u, "?") {
				sep = "&"
			}
			u += sep + "timestamp=" + ts + "&sign=" + url.QueryEscape(hmacB64(ch.Secret, ts+"\n"+ch.Secret))
		}
		return postJSON(u, map[string]any{"msgtype": "text", "text": map[string]string{"content": text}})
	case "feishu":
		if ch.URL == "" {
			return errors.New(L(e.Lang, "缺少 Webhook 地址", "missing webhook URL"))
		}
		msg := map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
		if ch.Secret != "" {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			msg["timestamp"], msg["sign"] = ts, hmacB64(ts+"\n"+ch.Secret, "")
		}
		return postJSON(ch.URL, msg)
	case "smtp":
		return sendMail(ch, title, body)
	}
	return errors.New(L(e.Lang, "未知渠道类型 ", "unknown channel type ") + ch.Type)
}

func sendMail(ch *Channel, subject, body string) error {
	if ch.Host == "" || ch.To == "" {
		return errors.New("缺少 SMTP 服务器或收件人")
	}
	port := ch.Port
	if port == 0 {
		port = map[string]int{"ssl": 465, "none": 25}[ch.TLS]
		if port == 0 {
			port = 587
		}
	}
	from := firstNonEmpty(ch.From, ch.User)
	to := strings.FieldsFunc(ch.To, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	addr := net.JoinHostPort(ch.Host, strconv.Itoa(port))
	enc := func(s string) string { return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?=" }
	msg := "From: " + from + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + enc(subject) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\nDate: " +
		time.Now().Format(time.RFC1123Z) + "\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(body)) + "\r\n"
	var conn net.Conn
	var err error
	d := &net.Dialer{Timeout: 15 * time.Second}
	if ch.TLS == "ssl" {
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: ch.Host})
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	c, err := smtp.NewClient(conn, ch.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if ch.TLS != "ssl" && ch.TLS != "none" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: ch.Host}); err != nil {
				return err
			}
		} else if ch.TLS == "starttls" {
			return errors.New("服务器不支持 STARTTLS")
		}
	}
	if ch.User != "" {
		if err := c.Auth(smtp.PlainAuth("", ch.User, ch.Pass, ch.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, t := range to {
		if err := c.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// cleanChannels validates channels coming from the admin UI.
func cleanChannels(in []*Channel) []*Channel {
	out := []*Channel{}
	seen := map[string]bool{}
	for _, c := range in {
		if c == nil || !channelTypes[c.Type] {
			continue
		}
		if c.ID == "" || seen[c.ID] {
			c.ID = uniqueID(func(id string) bool { return seen[id] })
		}
		seen[c.ID] = true
		c.Name = clip(strings.TrimSpace(c.Name), 50)
		if c.Name == "" {
			c.Name = c.Type
		}
		if c.Port < 0 || c.Port > 65535 {
			c.Port = 0
		}
		out = append(out, c)
	}
	return out
}
