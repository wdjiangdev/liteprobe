// LiteProbe — a lightweight self-hosted server probe.
// One static binary: `liteprobe server` runs the dashboard, `liteprobe agent` the node agent.
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/wdjiangdev/liteprobe/internal/agent"
	"github.com/wdjiangdev/liteprobe/internal/server"
)

var version = "dev"

//go:embed all:web install.sh
var assets embed.FS

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func usage() {
	fmt.Fprintf(os.Stderr, `LiteProbe %s

用法:
  liteprobe server [--listen 127.0.0.1:8090] [--data ./data] [--dist DIR] [--password PASS] [--trusted-proxies 127.0.0.1,::1]
  liteprobe agent  --server https://probe.example.com --token TOKEN [--name 名称] [--claim-code 认领码] [--config FILE] [--proc /host/proc]
  liteprobe passwd --data ./data --password NEWPASS [--reset-2fa]
  liteprobe backup --data ./data -o FILE [--no-history]
  liteprobe restore --data ./data FILE        （先停止服务）
  liteprobe version
`, version)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch os.Args[1] {
	case "server":
		fs := flag.NewFlagSet("server", flag.ExitOnError)
		listen := fs.String("listen", env("LP_LISTEN", "127.0.0.1:8090"), "listen address(es), comma separated")
		data := fs.String("data", env("LP_DATA", "./data"), "data directory")
		dist := fs.String("dist", env("LP_DIST", ""), "directory with agent binaries (liteprobe-linux-amd64/arm64); default <data>/../dist")
		pass := fs.String("password", os.Getenv("LP_ADMIN_PASSWORD"), "set admin password (first run / reset)")
		trusted := fs.String("trusted-proxies", env("LP_TRUSTED_PROXIES", server.DefaultTrustedProxies), "reverse proxies (IPs/CIDRs, comma separated) whose CF-Connecting-IP / X-Real-IP / X-Forwarded-For / X-Forwarded-Proto headers are trusted")
		fs.Parse(os.Args[2:])
		if *dist == "" {
			*dist = filepath.Join(filepath.Dir(filepath.Clean(*data)), "dist")
		}
		s, err := server.New(server.Options{Listen: *listen, DataDir: *data, DistDir: *dist, Version: version, Web: assets, Install: mustRead("install.sh"), TrustedProxies: *trusted})
		if err != nil {
			log.Fatal(err)
		}
		st := s.Store()
		if *pass != "" {
			h, err := server.HashPassword(*pass)
			if err != nil {
				log.Fatal(err)
			}
			st.D.Settings.AdminHash = h
		} else if st.D.Settings.AdminHash == "" {
			p := server.RandHex(8)
			h, err := server.HashPassword(p)
			if err != nil {
				log.Fatal(err)
			}
			st.D.Settings.AdminHash = h
			log.Printf("未设置管理员密码，已生成初始密码：%s （请登录后修改，或用 liteprobe passwd 重置）", p)
		}
		if err := s.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "agent":
		fs := flag.NewFlagSet("agent", flag.ExitOnError)
		srv := fs.String("server", env("LP_SERVER", ""), "server URL, e.g. https://probe.example.com")
		tok := fs.String("token", env("LP_TOKEN", ""), "node token or group registration token")
		cfg := fs.String("config", env("LP_CONFIG", ""), "file to persist the registered node token")
		proc := fs.String("proc", env("LP_PROC", "/proc"), "procfs root (use /host/proc in Docker with host /proc mounted)")
		root := fs.String("root", env("LP_ROOT", "/"), "filesystem root for disk usage (e.g. /host/root)")
		noUp := fs.Bool("no-update", os.Getenv("LP_NO_UPDATE") == "1", "disable self-update")
		insecure := fs.Bool("insecure", false, "skip TLS verification")
		name := fs.String("name", env("LP_NAME", ""), "node name when registering with a registration token")
		claimCode := fs.String("claim-code", env("LP_CLAIM_CODE", ""), "one-time code from the admin panel to claim a pending node together with --name")
		fs.Parse(os.Args[2:])
		agent.Bootstrap(version) // finish or roll back a self-update on trial
		a := agent.New(agent.Options{Server: *srv, Token: *tok, ConfigPath: *cfg, Proc: *proc, Root: *root, Version: version, NoUpdate: *noUp, Insecure: *insecure, Name: *name, ClaimCode: *claimCode})
		if err := a.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "passwd":
		fs := flag.NewFlagSet("passwd", flag.ExitOnError)
		data := fs.String("data", env("LP_DATA", "./data"), "data directory")
		pass := fs.String("password", "", "new admin password (signs out every session)")
		reset2fa := fs.Bool("reset-2fa", false, "turn off two-factor authentication (TOTP) and delete its backup codes")
		fs.Parse(os.Args[2:])
		if *pass == "" && !*reset2fa {
			log.Fatal("用法: liteprobe passwd --data DIR --password 新密码 [--reset-2fa]")
		}
		if *pass != "" && len(*pass) < 8 {
			log.Fatal("密码至少 8 位")
		}
		if len(*pass) > 72 {
			log.Fatal("密码不能超过 72 字节（约 24 个汉字）")
		}
		st, err := server.LoadStore(filepath.Join(*data, "data.json"))
		if err != nil {
			log.Fatal(err)
		}
		if *pass != "" {
			h, err := server.HashPassword(*pass)
			if err != nil || h == "" {
				log.Fatalf("生成密码哈希失败：%v", err)
			}
			st.D.Settings.AdminHash = h
			st.D.Sessions = nil // sign out everywhere
		}
		if *reset2fa {
			st.D.Settings.TOTPSecret, st.D.Settings.TOTPBackup, st.D.Settings.TOTPLastUse = "", nil, 0
		}
		if err := os.MkdirAll(*data, 0700); err != nil {
			log.Fatal(err)
		}
		if err := st.Save(); err != nil {
			log.Fatal(err)
		}
		if *pass != "" {
			fmt.Println("管理员密码已更新，所有登录会话已失效")
		}
		if *reset2fa {
			fmt.Println("两步验证已关闭")
		}
		fmt.Println("（请确保执行前已停止服务：systemctl stop liteprobe，然后再启动）")
	case "backup":
		fs := flag.NewFlagSet("backup", flag.ExitOnError)
		data := fs.String("data", env("LP_DATA", "./data"), "data directory")
		out := fs.String("o", "", "output file (default liteprobe-backup-YYYYMMDD-HHMM.tar.gz)")
		noHist := fs.Bool("no-history", false, "exclude history.gob")
		fs.Parse(os.Args[2:])
		if *out == "" {
			*out = server.BackupName(time.Now(), nil)
		}
		f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
		if err != nil {
			log.Fatal(err)
		}
		if err := server.CreateBackupFromDir(f, *data, version, !*noHist); err != nil {
			f.Close()
			os.Remove(*out)
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
		fmt.Println("备份已写入", *out)
	case "restore":
		fs := flag.NewFlagSet("restore", flag.ExitOnError)
		data := fs.String("data", env("LP_DATA", "./data"), "data directory")
		fs.Parse(os.Args[2:])
		if fs.NArg() != 1 {
			log.Fatal("用法: liteprobe restore --data DIR FILE")
		}
		fmt.Fprintln(os.Stderr, "注意：恢复前请先停止服务（systemctl stop liteprobe），否则运行中的服务会把旧数据写回。恢复完成后再启动。")
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			log.Fatal(err)
		}
		b, err := server.ReadBackup(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		ts, err := server.RestoreToDir(*data, b, "")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("已恢复：%d 个节点、%d 个分组，历史数据：%v；旧数据保存在 data.json.pre-import-%s\n", b.Nodes, b.Groups, b.Hist != nil, ts)
	case "version", "-v", "--version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}
}

func mustRead(name string) []byte {
	b, err := assets.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return b
}
