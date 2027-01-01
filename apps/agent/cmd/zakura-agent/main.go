package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	"github.com/Moonrend/Zakura/apps/agent/internal/desktop"
	"github.com/Moonrend/Zakura/apps/agent/internal/device"
	"github.com/Moonrend/Zakura/apps/agent/internal/dial"
	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	"github.com/Moonrend/Zakura/apps/agent/internal/host"
	"github.com/Moonrend/Zakura/apps/agent/internal/menubar"
	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/Moonrend/Zakura/apps/agent/internal/workspacestate"
)

func main() {
	if runtime.GOOS == "darwin" && len(os.Args) == 2 && os.Args[1] == "-check-mac-access" {
		fmt.Println(desktop.Access())
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "-retire-mac-app" {
		if err := sys.RemoveMacApp(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "-install-mac-app" {
		if err := sys.InstallMacApp(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if menubar.Reopen() {
		return
	}
	server := flag.String("server", env("ZAKURA_AGENT_SERVER", ""), "控制面 URL，如 https://zakura.example")
	token := flag.String("token", "", "rnr_ 节点令牌")
	kind := flag.String("kind", env("ZAKURA_AGENT_KIND", "computer"), "computer 或 server")
	data := flag.String("data", env("ZAKURA_AGENT_DATA_DIR", sys.DefaultDataDir()), "数据目录")
	bootstrapDir := flag.String("bootstrap", env("ZAKURA_NODE_BOOTSTRAP_DIR", ""), "Compose 安装凭证目录")
	healthcheck := flag.Bool("healthcheck", false, "检查控制面连接、Docker 与数据卷")
	check := flag.String("check-device", "", "验证已安装设备的目标与身份")
	plan := flag.String("install-plan", "", "列出本次服务标识和可替换的直连服务")
	legacy := flag.String("match-legacy", "", "核对旧服务的设备凭据")
	prepare := flag.String("prepare-device", "", "初始化设备身份目录（授权只从标准输入读取）")
	nodeID := flag.String("node-id", "", "目标设备 ID")
	control := flag.String("control", "", "公开安装地址")
	flag.Parse()
	if *prepare != "" || *check != "" || *legacy != "" || *plan != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		t := device.Target{Control: *control, Server: *server, ID: *nodeID, Kind: *kind}
		if *plan != "" {
			names, err := device.InstallPlan(ctx, *plan, t)
			if err != nil {
				log.Fatal(err)
			}
			for _, name := range names {
				fmt.Println(name)
			}
			return
		}
		if *legacy != "" {
			if !device.MatchLegacy(t, *legacy, os.Stdin) {
				os.Exit(1)
			}
			return
		}
		if *check != "" {
			if device.Check(ctx, *check, t) != nil {
				os.Exit(1)
			}
			return
		}
		if err := device.Prepare(ctx, *prepare, t, os.Stdin); err != nil {
			log.Fatal(err)
		}
		return
	}
	deviceDir := os.Getenv("ZAKURA_AGENT_DEVICE_DIR")
	state := env("ZAKURA_AGENT_STATE_DIR", *data)
	volume := env("ZAKURA_WORKSPACE_VOLUME", "")
	if *healthcheck {
		if err := checkHealth(state, *data, volume); err != nil {
			log.Fatal(err)
		}
		return
	}

	if *token == "" {
		*token = env("ZAKURA_AGENT_TOKEN", "")
	}
	if path := os.Getenv("ZAKURA_AGENT_TOKEN_FILE"); path != "" {
		if *token != "" {
			log.Fatal("specify only one node credential source")
		}
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 4096 {
			log.Fatal("invalid node credential file")
		}
		*token = strings.TrimSpace(string(b))
	}
	if deviceDir != "" && (*token != "" || *bootstrapDir != "" || os.Getenv("ZAKURA_AGENT_CERT_FILE") != "" || os.Getenv("ZAKURA_AGENT_KEY_FILE") != "" || os.Getenv("ZAKURA_AGENT_CA_FILE") != "") {
		log.Fatal("conflicting device identity sources")
	}
	if *server == "" || *token == "" && *bootstrapDir == "" && deviceDir == "" {
		fmt.Fprintf(os.Stderr, "用法: zakura-agent -server URL (-token rnr_... | -bootstrap DIR) [-kind computer|server]\n")
		os.Exit(2)
	}
	if *kind != "computer" && *kind != "server" {
		log.Fatal("invalid runner kind")
	}
	if err := dial.Validate(*server); err != nil {
		log.Fatal(err)
	}
	sys.SetServerURL(*server)
	if err := host.EnsureDir(*data); err != nil {
		log.Fatal(err)
	}

	if *bootstrapDir != "" {
		if *kind != "server" || *token != "" || state == *data {
			log.Fatal("Compose bootstrap requires kind=server, a separate state directory, and no explicit token")
		}
		if err := host.EnsureDir(state); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("zakura-agent %s 启动 kind=%s goos=%s/%s data=%s", sys.Version, *kind, runtime.GOOS, runtime.GOARCH, *data)
	menu, err := menubar.New(*kind, deviceDir)
	if err != nil {
		log.Fatal(err)
	}
	h := rpc.New(*kind, *data)
	if menu != nil {
		h.AttachMenu(menu)
	}
	// Startup failures must stop the process with a non-zero status so that
	// supervisors and operators see a crash instead of a clean exit.
	run := func(ctx context.Context) error {
		if deviceDir != "" {
			device.Run(ctx, deviceDir, *server, *kind, func(session context.Context, token string, cfg *tls.Config) {
				dial.Loop(session, dial.Config{ServerURL: *server, Token: token, DeviceTLS: cfg, Kind: *kind, Handler: h})
			})
			return nil
		}
		nodeToken := *token
		var heartbeat func(bool)
		if *bootstrapDir != "" {
			if volume != "" {
				if err := docker.VerifyWorkspaceVolume(ctx, volume, *data); err != nil {
					return fmt.Errorf("node storage preflight: %w", err)
				}
			}
			store := workspacestate.Store{StateRoot: state, DataRoot: *data, VolumeName: volume}
			identity, err := store.Identity(ctx)
			if err != nil {
				return fmt.Errorf("node storage identity: %w", err)
			}
			beat, closeHealth, err := startHealth(state)
			if err != nil {
				return fmt.Errorf("node health state: %w", err)
			}
			defer closeHealth()
			heartbeat = beat
			log.Print("node enrollment: waiting for administrator setup")
			credential, err := bootstrap.Wait(ctx, *server, *bootstrapDir, state, identity.Incarnation)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("node enrollment: %w", err)
			}
			nodeToken = credential.Token
		}
		dial.Loop(ctx, dial.Config{
			ServerURL: *server,
			Token:     nodeToken,
			Kind:      *kind,
			Handler:   h,
			Heartbeat: heartbeat,
		})
		return nil
	}
	if managed, err := runService(func(ctx context.Context) {
		if err := run(ctx); err != nil {
			log.Fatalf("zakura-agent fatal: %v", err)
		}
	}); err != nil {
		log.Fatal(err)
	} else if managed {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if h.Menu != nil {
		err = menu.Run(ctx, run)
	} else {
		err = run(ctx)
	}
	stop()
	if err != nil {
		log.Fatalf("zakura-agent fatal: %v", err)
	}
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
