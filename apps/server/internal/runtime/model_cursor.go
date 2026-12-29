// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Keep SDK storage and analytics out of the server's HOME. Only the login URL
// is public. Tokens travel on the child pipe, never argv, env or stderr.
func cursorCommand(ctx context.Context, mode string) (*exec.Cmd, func(), error) {
	dir, err := os.MkdirTemp("", "zakura-cursor-*")
	if err != nil {
		return nil, nil, err
	}
	helper := firstNonEmpty(os.Getenv("ZAKURA_CURSOR_HELPER"), "/app/cursor/index.mjs")
	cmd := exec.CommandContext(ctx, "node", helper, mode)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "DO_NOT_TRACK=1"}
	return cmd, func() { _ = os.RemoveAll(dir) }, nil
}

func (h *handler) startCursorLogin(request context.Context) (string, *subscriptionFlow, error) {
	unavailable := errors.New("无法启动 Cursor 官方 SDK，请检查服务端 SDK 安装和网络连接")
	ctx, cancel := context.WithCancel(h.deps.RunContext())
	cmd, cleanup, err := cursorCommand(ctx, "login")
	if err != nil {
		cancel()
		return "", nil, unavailable
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		cancel()
		cleanup()
		return "", nil, unavailable
	}
	urls := make(chan string, 1)
	tokens := make(chan subscriptionToken, 1)
	go func() {
		defer cleanup()
		defer close(tokens)
		defer close(urls)
		decoder := json.NewDecoder(io.LimitReader(pipe, 1<<20))
		var prompt struct{ URL string }
		var result struct {
			APIKey            string
			APIKeyExpiresAtMs int64
		}
		if decoder.Decode(&prompt) != nil || !validSubscriptionURL(prompt.URL, "cursor") {
			cancel()
			_ = cmd.Wait()
			return
		}
		urls <- prompt.URL
		err := decoder.Decode(&result)
		if cmd.Wait() == nil && err == nil {
			tokens <- subscriptionToken{Access: result.APIKey, Expiry: result.APIKeyExpiresAtMs}
		}
	}()
	select {
	case link := <-urls:
		if link != "" {
			return link, &subscriptionFlow{ctx: ctx, cancel: cancel, cursor: tokens, interval: 3}, nil
		}
	case <-request.Done():
	}
	cancel()
	return "", nil, unavailable
}

// Never grant a model running inside the control plane access to local tools.
func cursorPrompt(ctx context.Context, tenant, operation string, route ModelRoute, upstream Upstream, cfg upstreamConfig, chat map[string]any, streaming bool) (*ProviderResponse, error) {
	if len(gwSlice(chat["tools"])) > 0 {
		return nil, gatewayParameterError("Cursor SDK text-only route does not support tools")
	}
	var prompt strings.Builder
	for _, raw := range gwSlice(chat["messages"]) {
		m := gwMap(raw)
		for _, part := range gwSlice(m["content"]) {
			if gwMap(part)["type"] != "text" {
				return nil, gatewayParameterError("Cursor SDK requires text input")
			}
		}
		prompt.WriteString(gwStr(m["role"]) + ": " + gwContentText(m["content"]) + "\n")
	}
	started := time.Now()
	cmd, cleanup, err := cursorCommand(ctx, "prompt")
	if err != nil {
		return nil, err
	}
	defer cleanup()
	cmd.Stdin = bytes.NewReader(rawJSON(map[string]string{"apiKey": cfg.APIKey, "model": route.Model, "text": prompt.String()}))
	data, err := cmd.Output()
	var reply struct {
		Text  string
		Usage *struct{ InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens, ReasoningTokens int }
	}
	if err != nil || json.Unmarshal(data, &reply) != nil || reply.Text == "" {
		return nil, errors.New("Cursor SDK 未返回文本，请检查账号权限和所选模型")
	}
	res := gwResult{ID: gwID("chatcmpl-"), Model: route.Model, Text: reply.Text, Finish: "stop"}
	if u := reply.Usage; u != nil {
		res.Usage = gwUsage{Seen: true, Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens, Reasoning: u.ReasoningTokens}
	}
	return &ProviderResponse{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(rawJSON(encodeChatCompletion(res)))), Protocol: upstream.Protocol, Operation: operation, Stream: streaming, Model: route.Model, UpstreamName: upstream.Name, Tenant: tenant, started: started}, nil
}

func listCursorModels(ctx context.Context, key string) ([]remoteModel, error) {
	cmd, cleanup, err := cursorCommand(ctx, "models")
	if err != nil {
		return nil, err
	}
	defer cleanup()
	cmd.Stdin = strings.NewReader(key)
	output, err := cmd.Output()
	var items []struct{ ID, Name, DisplayName string }
	if err != nil || json.Unmarshal(output, &items) != nil {
		return nil, errors.New("Cursor SDK 无法获取模型列表，请检查登录状态")
	}
	var models []remoteModel
	for _, item := range items {
		if item.ID != "" {
			models = append(models, remoteModel{ID: item.ID, Name: firstNonEmpty(item.DisplayName, item.Name, item.ID), Capability: "chat", OwnedBy: "cursor"})
		}
	}
	return models, nil
}
