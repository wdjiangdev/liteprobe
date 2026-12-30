package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/fsutil"
	"github.com/wdjiangdev/liteprobe/internal/history"
)

// 备份文件：一个 tar.gz，内含
//   liteprobe-backup.json  元信息（格式版本、程序版本、创建时间、是否含历史）
//   data.json              全部配置（节点、分组、设置……）
//   history.gob            可选，历史曲线（本身是 gzip+gob）

const (
	backupMetaName = "liteprobe-backup.json"
	maxDataSize    = 64 << 20  // data.json 上限
	maxHistSize    = 512 << 20 // history.gob 上限
	maxBackupSize  = maxDataSize + maxHistSize + 1<<20
	keepPreImport  = 5 // 导入前留存的旧数据份数
)

type BackupMeta struct {
	Format  int    `json:"format"`
	Version string `json:"version"`
	Created int64  `json:"created"`
	History bool   `json:"history"`
}

// BackupName returns liteprobe-backup-YYYYMMDD-HHMM.tar.gz in loc.
func BackupName(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return "liteprobe-backup-" + t.In(loc).Format("20060102-1504") + ".tar.gz"
}

// WriteBackup writes a backup archive. hist may be nil (no history).
func WriteBackup(w io.Writer, version string, data []byte, hist []byte) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	meta, _ := json.MarshalIndent(BackupMeta{Format: 1, Version: version, Created: time.Now().Unix(), History: hist != nil}, "", "  ")
	add := func(name string, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(b)), ModTime: time.Now(), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	if err := add(backupMetaName, meta); err != nil {
		return err
	}
	if err := add("data.json", data); err != nil {
		return err
	}
	if hist != nil {
		if err := add("history.gob", hist); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// Backup is a parsed and validated backup archive.
type Backup struct {
	Meta          BackupMeta
	Data          []byte // raw data.json
	D             Data   // parsed
	Hist          []byte // raw history.gob, nil when absent
	Nodes, Groups int
}

// errBackupTooLarge marks a decompressed stream over the backup size cap.
var errBackupTooLarge = errors.New("backup too large")

// capReader reads at most n bytes and then fails with errBackupTooLarge (an
// io.LimitReader would end in a plain EOF that tar reports as corruption).
type capReader struct {
	r io.Reader
	n int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.n <= 0 {
		var one [1]byte
		if k, _ := c.r.Read(one[:]); k > 0 {
			return 0, errBackupTooLarge
		}
		return 0, io.EOF
	}
	if int64(len(p)) > c.n {
		p = p[:c.n]
	}
	k, err := c.r.Read(p)
	c.n -= int64(k)
	return k, err
}

// backupReadErr names a size overrun (decompressed cap or upload limit) as
// too large instead of reporting it as a corrupt archive.
func backupReadErr(err error) error {
	var mbe *http.MaxBytesError
	if errors.Is(err, errBackupTooLarge) || errors.As(err, &mbe) {
		return errors.New("备份文件过大")
	}
	return fmt.Errorf("备份文件损坏：%v", err)
}

// ReadBackup parses and validates a backup archive.
func ReadBackup(r io.Reader) (*Backup, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errors.New("不是有效的备份文件（需要 LiteProbe 导出的 .tar.gz）")
	}
	// Cap the total decompressed stream: per-entry limits alone let a
	// gzip bomb burn CPU/memory through thousands of skipped entries.
	tr := tar.NewReader(&capReader{r: gz, n: maxBackupSize + 4<<20})
	b := &Backup{}
	var gotMeta bool
	entries := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, backupReadErr(err)
		}
		if entries++; entries > 16 {
			return nil, errors.New("备份文件条目过多")
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := filepath.Base(h.Name)
		var lim int64
		switch name {
		case backupMetaName:
			lim = 1 << 16
		case "data.json":
			lim = maxDataSize
		case "history.gob":
			lim = maxHistSize
		default:
			continue
		}
		buf, err := io.ReadAll(io.LimitReader(tr, lim+1))
		if err != nil {
			return nil, backupReadErr(err)
		}
		if int64(len(buf)) > lim {
			return nil, fmt.Errorf("备份文件过大：%s", name)
		}
		switch name {
		case backupMetaName:
			if json.Unmarshal(buf, &b.Meta) != nil {
				return nil, errors.New("备份元信息损坏")
			}
			gotMeta = true
		case "data.json":
			b.Data = buf
		case "history.gob":
			b.Hist = buf
		}
	}
	if !gotMeta {
		return nil, errors.New("不是 LiteProbe 备份文件（缺少 " + backupMetaName + "）")
	}
	if len(bytes.TrimSpace(b.Data)) == 0 {
		return nil, errors.New("备份里没有 data.json")
	}
	if err := json.Unmarshal(b.Data, &b.D); err != nil {
		return nil, fmt.Errorf("data.json 无法解析：%v", err)
	}
	b.D.Sanitize() // drop null entries, make ids/tokens unique; LoadStore repeats it on the written file
	if b.D.Settings.AdminHash == "" && len(b.D.Nodes) == 0 && len(b.D.Groups) == 0 {
		return nil, errors.New("data.json 内容为空")
	}
	if b.Hist != nil {
		if _, err := history.Decode(bytes.NewReader(b.Hist)); err != nil {
			return nil, fmt.Errorf("history.gob 无法解析：%v", err)
		}
	}
	b.Nodes, b.Groups = len(b.D.Nodes), len(b.D.Groups)
	return b, nil
}

// CreateBackupFromDir builds a backup from the files in a data directory (CLI).
func CreateBackupFromDir(w io.Writer, dir, version string, withHist bool) error {
	data, err := os.ReadFile(filepath.Join(dir, "data.json"))
	if err != nil {
		return err
	}
	var d Data
	if err := json.Unmarshal(data, &d); err != nil {
		return fmt.Errorf("data.json 无法解析：%v", err)
	}
	var hist []byte
	if withHist {
		hist, err = os.ReadFile(filepath.Join(dir, "history.gob"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return WriteBackup(w, version, data, hist)
}

// RestoreToDir writes a validated backup into dir. The previous files are
// kept as data.json.pre-import-<ts> / history.gob.pre-import-<ts>.
// keepSecret, when non-empty, replaces the session secret so existing admin
// sessions stay valid. Returns the timestamp suffix used.
func RestoreToDir(dir string, b *Backup, keepSecret string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	ts := time.Now().Format("20060102-150405")
	dataPath := filepath.Join(dir, "data.json")
	histPath := filepath.Join(dir, "history.gob")
	if err := copyFile(dataPath, dataPath+".pre-import-"+ts); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("保留旧数据失败：%v", err)
	}
	data := b.Data
	if keepSecret != "" && b.D.Settings.SessionSecret != keepSecret {
		d := b.D
		d.Settings.SessionSecret = keepSecret
		nb, err := json.MarshalIndent(&d, "", "  ")
		if err != nil {
			return "", err
		}
		data = nb
	}
	if b.Hist != nil {
		if err := copyFile(histPath, histPath+".pre-import-"+ts); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("保留旧历史失败：%v", err)
		}
	}
	if err := fsutil.WriteAtomic(dataPath, data, 0600); err != nil {
		return "", err
	}
	if b.Hist != nil {
		if err := fsutil.WriteAtomic(histPath, b.Hist, 0600); err != nil {
			// Two files cannot be swapped atomically; roll data.json back
			// so a failed restore never leaves new config + old history.
			if rb, rerr := os.ReadFile(dataPath + ".pre-import-" + ts); rerr == nil {
				_ = fsutil.WriteAtomic(dataPath, rb, 0600)
			} else {
				os.Remove(dataPath)
			}
			return "", err
		}
	}
	prunePreImport(dir)
	return ts, nil
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(dst, b, 0600)
}

// prunePreImport keeps only the newest keepPreImport pre-import copies of each file.
func prunePreImport(dir string) {
	for _, base := range []string{"data.json", "history.gob"} {
		m, _ := filepath.Glob(filepath.Join(dir, base+".pre-import-*"))
		var keep []string
		for _, p := range m {
			if !strings.HasSuffix(p, ".bak") && !strings.HasSuffix(p, ".tmp") {
				keep = append(keep, p)
			}
		}
		sort.Strings(keep)
		for i := 0; i < len(keep)-keepPreImport; i++ {
			os.Remove(keep[i])
			os.Remove(keep[i] + ".bak")
		}
	}
}

// ---------- server side ----------

// snapshot returns the current data.json and (optionally) history bytes.
func (s *Server) snapshot(withHist bool) ([]byte, []byte, error) {
	s.store.mu.RLock()
	data, err := json.MarshalIndent(&s.store.D, "", "  ")
	s.store.mu.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	var hist []byte
	if withHist {
		var buf bytes.Buffer
		if err := s.hist.Encode(&buf); err != nil {
			return nil, nil, err
		}
		hist = buf.Bytes()
	}
	return data, hist, nil
}

func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	withHist := r.URL.Query().Get("history") != "0"
	data, hist, err := s.snapshot(withHist)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	var buf bytes.Buffer
	if err := WriteBackup(&buf, s.opt.Version, data, hist); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+BackupName(time.Now(), s.tz())+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Write(buf.Bytes())
}

// handleBackupImport accepts the raw archive as the request body.
// ?dry=1 only validates and reports what the archive holds.
func (s *Server) handleBackupImport(w http.ResponseWriter, r *http.Request) {
	// archives can be hundreds of MB over a slow link: allow longer than the
	// server-wide 30s ReadTimeout for this (admin-only) upload.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Minute))
	b, err := ReadBackup(http.MaxBytesReader(w, r.Body, maxBackupSize))
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	info := map[string]any{"ok": true, "nodes": b.Nodes, "groups": b.Groups, "history": b.Hist != nil,
		"version": b.Meta.Version, "created": b.Meta.Created}
	if r.URL.Query().Get("dry") == "1" {
		writeJSON(w, info)
		return
	}
	ts, err := s.restoreLive(b)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	info["pre_import"] = "data.json.pre-import-" + ts
	writeJSON(w, info)
}

// restoreLive writes the backup to disk and swaps it into the running server.
func (s *Server) restoreLive(b *Backup) (string, error) {
	s.restoreMu.Lock()
	defer s.restoreMu.Unlock()
	// Hold saveMu (lock order saveMu -> mu, same as Save) plus the store
	// write lock for the whole swap: a Save that already marshaled the old
	// data must not land after the restore and write the old data back.
	s.store.saveMu.Lock()
	s.store.mu.RLock()
	secret, oldHash := s.store.D.Settings.SessionSecret, s.store.D.Settings.AdminHash
	sessions := s.store.D.Sessions // the admin doing the restore stays signed in
	s.store.mu.RUnlock()
	// File IO runs under saveMu only (no Save can land meanwhile); holding
	// store.mu across it would stall every agent report and API call.
	ts, err := RestoreToDir(s.opt.DataDir, b, secret)
	if err != nil {
		s.store.saveMu.Unlock()
		return "", err
	}
	ns, err := LoadStore(filepath.Join(s.opt.DataDir, "data.json"))
	if err != nil {
		s.store.saveMu.Unlock()
		return "", err
	}
	s.store.mu.Lock()
	s.store.D = ns.D
	s.store.D.Settings.SessionSecret = secret
	s.store.D.Sessions = sessions
	if s.store.D.Settings.AdminHash == "" { // never lock the admin out
		s.store.D.Settings.AdminHash = oldHash
	}
	s.store.mu.Unlock()
	s.store.saveMu.Unlock()
	if b.Hist != nil {
		if m, err := history.Decode(bytes.NewReader(b.Hist)); err == nil {
			s.hist.Replace(m)
		}
	}
	s.setLoc()
	s.alert.Forget("")
	// drop every agent connection: they reconnect and authenticate against the restored nodes
	s.mu.Lock()
	var conns []*agentConn
	for id, rt := range s.rt {
		if rt.conn != nil {
			conns = append(conns, rt.conn)
		}
		delete(s.rt, id)
	}
	s.svcRes = map[string]map[string]*taskRes{}
	s.pingRes = map[string]map[string]*taskRes{}
	s.svcNext = map[string]time.Time{}
	s.mu.Unlock()
	for _, c := range conns {
		c.ws.Close()
	}
	s.store.invalidateSaved() // the file on disk is the restored one, not our last write
	if err := s.store.Save(); err != nil {
		log.Printf("save after restore: %v", err)
	}
	log.Printf("已从备份恢复数据（%d 个节点），旧数据保存在 data.json.pre-import-%s", b.Nodes, ts)
	return ts, nil
}

// ---------- local auto backup ----------

// Automatic backups are liteprobe-backup-YYYYMMDD-HHMM.tar.gz; ones made with
// "backup now" carry a -manual suffix so they neither count as the day's
// automatic backup nor push automatic ones out of the rotation.
var autoBackupRe = regexp.MustCompile(`^liteprobe-backup-\d{8}-\d{4}(-manual)?\.tar\.gz$`)

func isManualBackup(name string) bool { return strings.HasSuffix(name, "-manual.tar.gz") }

func (s *Server) backupDir() string { return filepath.Join(s.opt.DataDir, "backups") }

// WriteLocalBackup saves a backup into <data>/backups and prunes to keep the
// newest N of the same kind (automatic or manual).
func (s *Server) WriteLocalBackup(withHist bool, keep int) (string, error) {
	return s.writeLocalBackup(withHist, keep, false)
}

func (s *Server) writeLocalBackup(withHist bool, keep int, manual bool) (string, error) {
	data, hist, err := s.snapshot(withHist)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := WriteBackup(&buf, s.opt.Version, data, hist); err != nil {
		return "", err
	}
	dir := s.backupDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	name := BackupName(time.Now(), s.tz())
	if manual {
		name = strings.TrimSuffix(name, ".tar.gz") + "-manual.tar.gz"
	}
	if err := fsutil.WriteAtomic(filepath.Join(dir, name), buf.Bytes(), 0600); err != nil {
		return "", err
	}
	os.Remove(filepath.Join(dir, name+".bak"))
	if keep < 1 {
		keep = 7
	}
	n := 0
	for _, b := range s.localBackups() {
		if isManualBackup(b.Name) != manual {
			continue
		}
		if n++; n > keep {
			os.Remove(filepath.Join(dir, b.Name))
		}
	}
	return name, nil
}

type localBackup struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Time int64  `json:"time"`
}

// localBackups lists <data>/backups newest first.
func (s *Server) localBackups() []localBackup {
	ents, _ := os.ReadDir(s.backupDir())
	var out []localBackup
	for _, e := range ents {
		if !autoBackupRe.MatchString(e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, localBackup{e.Name(), fi.Size(), fi.ModTime().Unix()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

// maybeAutoBackup runs once a day after 04:00 local time when enabled.
func (s *Server) maybeAutoBackup(now time.Time) {
	s.store.mu.RLock()
	on, keep, withHist := s.store.D.Settings.AutoBackup, s.store.D.Settings.AutoBackupKeep, !s.store.D.Settings.AutoBackupNoHist
	s.store.mu.RUnlock()
	if !on {
		return
	}
	n := now.In(s.tz())
	if n.Hour() < 4 {
		return
	}
	today := n.Format("20060102")
	for _, b := range s.localBackups() {
		if !isManualBackup(b.Name) {
			if strings.HasPrefix(b.Name, "liteprobe-backup-"+today) {
				return
			}
			break
		}
	}
	if name, err := s.WriteLocalBackup(withHist, keep); err != nil {
		log.Printf("自动备份失败：%v", err)
	} else {
		log.Printf("自动备份完成：%s", name)
	}
}

func (s *Server) handleLocalBackups(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"ok": true, "backups": s.localBackups()})
}

func (s *Server) handleLocalBackupNow(w http.ResponseWriter, r *http.Request) {
	s.store.mu.RLock()
	keep, withHist := s.store.D.Settings.AutoBackupKeep, !s.store.D.Settings.AutoBackupNoHist
	s.store.mu.RUnlock()
	name, err := s.writeLocalBackup(withHist, keep, true)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "name": name})
}

func (s *Server) handleLocalBackupGet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !autoBackupRe.MatchString(name) {
		httpErr(w, 404, "不存在")
		return
	}
	p := filepath.Join(s.backupDir(), name)
	if _, err := os.Stat(p); err != nil {
		httpErr(w, 404, "不存在")
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, p)
}
