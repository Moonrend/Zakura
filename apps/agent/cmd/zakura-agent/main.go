package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	"github.com/Moonrend/Zakura/apps/agent/internal/dial"
	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	"github.com/Moonrend/Zakura/apps/agent/internal/host"
	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/Moonrend/Zakura/apps/agent/internal/workspacestate"
)

func main() {
	server := flag.String("server", env("ZAKURA_AGENT_SERVER", ""), "控制面 URL，如 https://zakura.example")
	token := flag.String("token", "", "rnr_ 节点令牌")
	kind := flag.String("kind", env("ZAKURA_AGENT_KIND", "computer"), "computer 或 server")
	data := flag.String("data", env("ZAKURA_AGENT_DATA_DIR", sys.DefaultDataDir()), "数据目录")
	bootstrapDir := flag.String("bootstrap", env("ZAKURA_NODE_BOOTSTRAP_DIR", ""), "Compose 安装凭证目录")
	healthcheck := flag.Bool("healthcheck", false, "检查控制面连接、Docker 与数据卷")
	flag.Parse()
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
	if *server == "" || *token == "" && *bootstrapDir == "" {
		fmt.Fprintf(os.Stderr, "用法: zakura-agent -server URL (-token rnr_... | -bootstrap DIR) [-kind computer|server]\n")
		os.Exit(2)
	}
	if *kind != "computer" && *kind != "server" {
		*kind = "computer"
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
	h := rpc.New(*kind, *data)
	// Startup failures must stop the process with a non-zero status so that
	// supervisors and operators see a crash instead of a clean exit.
	run := func(ctx context.Context) error {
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
	err := run(ctx)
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
