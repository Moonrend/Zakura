//go:build !windows

// SPDX-License-Identifier: AGPL-3.0-or-later
package rpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Use an offline, disposable registry image without mounting any host data.
// Exercise the CLI parser and an unauthenticated status, never request a code.
func TestACPLoginTTYDocker(t *testing.T) {
	image := os.Getenv("ZAKURA_ACP_TEST_LOGIN_IMAGE")
	if image == "" {
		t.Skip("set ZAKURA_ACP_TEST_LOGIN_IMAGE to the local registry image")
	}
	if !regexp.MustCompile(`^ghcr\.io/moonrend/acp-registry/(codex-acp|grok-build):[0-9.]+$`).MatchString(image) {
		t.Fatal("unexpected image")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "run", "--pull=never", "--network=none", "--detach", "--entrypoint", "/bin/sh", image, "-c", "sleep 60").Output()
	id := strings.TrimSpace(string(out))
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(id) {
		t.Fatal("unable to start offline CLI fixture", err)
	}
	defer func() {
		if err := exec.Command("docker", "rm", "-fv", id).Run(); err != nil {
			t.Error(err)
		}
	}()
	h := New("computer", t.TempDir())
	const codex = "/usr/local/lib/node_modules/@agentclientprotocol/codex-acp/node_modules/.bin/codex"
	type probe struct {
		name string
		argv []string
		want int
	}
	cases := []probe{{"codex-device-help", []string{codex, "login", "--device-auth", "--help"}, 0}, {"codex-no-account", []string{codex, "login", "status"}, 1}}
	if strings.Contains(image, "/grok-build:") {
		cases = []probe{{"grok-device-help", []string{"grok", "login", "--device-auth", "--help"}, 0}}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"id": id, "tty": true, "command": tc.argv, "env": map[string]string{"HOME": "/tmp/acp-empty", "GROK_DISABLE_AUTOUPDATER": "1"}})
			events := make(chan Msg, 8)
			h.Dispatch(ctx, Msg{ID: "start", Method: "docker.exec.start", Params: raw}, func(m Msg) {
				if m.Chan != "stdout" {
					events <- m
				}
			})
			var status struct{ ExitCode *int }
			var started struct {
				Mode string
				ID   string
			}
			var exitStream string
			for status.ExitCode == nil || started.ID == "" {
				select {
				case <-ctx.Done():
					t.Fatal("missing TTY exit")
				case msg := <-events:
					if msg.Error != "" {
						t.Fatal("Runner rejected TTY start")
					}
					if msg.ID == "start" {
						if json.Unmarshal(msg.Result, &started) != nil || started.Mode != "pty" {
							t.Fatal("expected a PTY")
						}
					}
					if msg.Chan == "exit" {
						exitStream = msg.Stream
						data, e := base64.StdEncoding.DecodeString(msg.Data)
						if e != nil || json.Unmarshal(data, &status) != nil || status.ExitCode == nil {
							t.Fatal("missing exit status")
						}
					}
				}
			}
			if started.ID != exitStream || *status.ExitCode != tc.want {
				t.Fatal("incorrect terminal result", *status.ExitCode)
			}
			t.Log("observed TTY exit", *status.ExitCode)
		})
	}
}
