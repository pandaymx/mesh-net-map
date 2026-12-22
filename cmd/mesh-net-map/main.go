package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/probe"
	"github.com/pandaymx/mesh-net-map/internal/server"
	"github.com/pandaymx/mesh-net-map/internal/speedtest"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:4310", "HTTP listen address")
	tsBin := flag.String("tailscale-bin", "", "Path to tailscale / tailscale.exe binary")
	interval := flag.Int("interval", 10, "Probe interval in seconds (min 3)")
	dataDir := flag.String("data-dir", "./data", "Directory for state and speedtest history persistence")
	demo := flag.Bool("demo", false, "Run with realistic simulated multi-region Tailnet topology")
	agent := flag.Bool("agent", false, "Run in lightweight peer agent mode (binds 0.0.0.0:4310 by default)")
	flag.Parse()

	listenAddr := *addr
	if *agent && listenAddr == "127.0.0.1:4310" {
		listenAddr = "0.0.0.0:4310"
	}

	tsClient := tailscale.NewClient(*tsBin)
	cfg := model.ProbeConfig{
		IntervalSec:        *interval,
		DemoMode:           *demo,
		IncludeColdStandby: false,
	}
	eng := probe.NewEngine(tsClient, *dataDir, cfg)

	selfURL := "http://" + listenAddr
	if strings.HasPrefix(listenAddr, "0.0.0.0:") {
		selfURL = "http://127.0.0.1:" + strings.TrimPrefix(listenAddr, "0.0.0.0:")
	} else if strings.HasPrefix(listenAddr, ":") {
		selfURL = "http://127.0.0.1" + listenAddr
	}
	runner := speedtest.NewRunner(*dataDir, selfURL)

	srv := server.New(eng, runner, tsClient, getStaticFS(), *agent)
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go eng.Run(ctx)

	modeLabel := "LIVE 实测"
	if eng.IsDemo() {
		modeLabel = "DEMO 演示"
	}
	if *agent {
		modeLabel += " + AGENT 对端测速节点"
	}
	fmt.Println("╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║  mesh-net-map · Tailscale 私有网状拓扑延迟热力图 & 测速仪     ║")
	fmt.Println("╠══════════════════════════════════════════════════════════════╣")
	fmt.Printf("║  监听地址  : http://%-40s ║\n", listenAddr)
	fmt.Printf("║  运行模式  : %-47s ║\n", modeLabel)
	if tsClient.Available() {
		fmt.Printf("║  Tailscale : %-47s ║\n", truncate(tsClient.Bin, 47))
	} else {
		fmt.Printf("║  Tailscale : %-47s ║\n", "未检测到 CLI，已自动切换至 DEMO 演示模式")
	}
	fmt.Printf("║  探测周期  : %d 秒 · 数据目录: %-30s ║\n", *interval, truncate(*dataDir, 30))
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server failed: %v", err)
		}
	}()

	<-ctx.Done()
	fmt.Println("\n正在优雅退出 mesh-net-map ...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "..." + s[len(s)-(max-3):]
}
