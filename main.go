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
  liteprobe server [--listen 127.0.0.1:8090] [--data ./data] [--dist DIR] [--password PASS]
  liteprobe agent  --server https://probe.example.com --token TOKEN [--config FILE] [--proc /host/proc]
  liteprobe passwd --data ./data --password NEWPASS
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
		fs.Parse(os.Args[2:])
		if *dist == "" {
			*dist = filepath.Join(filepath.Dir(filepath.Clean(*data)), "dist")
		}
		s, err := server.New(server.Options{Listen: *listen, DataDir: *data, DistDir: *dist, Version: version, Web: assets, Install: mustRead("install.sh")})
		if err != nil {
			log.Fatal(err)
		}
		st := s.Store()
		if *pass != "" {
			h, _ := server.HashPassword(*pass)
			st.D.Settings.AdminHash = h
		} else if st.D.Settings.AdminHash == "" {
			p := server.RandHex(8)
			h, _ := server.HashPassword(p)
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
		fs.Parse(os.Args[2:])
		a := agent.New(agent.Options{Server: *srv, Token: *tok, ConfigPath: *cfg, Proc: *proc, Root: *root, Version: version, NoUpdate: *noUp, Insecure: *insecure})
		if err := a.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "passwd":
		fs := flag.NewFlagSet("passwd", flag.ExitOnError)
		data := fs.String("data", env("LP_DATA", "./data"), "data directory")
		pass := fs.String("password", "", "new admin password")
		fs.Parse(os.Args[2:])
		if len(*pass) < 8 {
			log.Fatal("密码至少 8 位")
		}
		st, err := server.LoadStore(filepath.Join(*data, "data.json"))
		if err != nil {
			log.Fatal(err)
		}
		h, _ := server.HashPassword(*pass)
		st.D.Settings.AdminHash = h
		if err := os.MkdirAll(*data, 0700); err != nil {
			log.Fatal(err)
		}
		if err := st.Save(); err != nil {
			log.Fatal(err)
		}
		fmt.Println("管理员密码已更新（请确保执行前已停止服务：systemctl stop liteprobe，然后再启动）")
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
