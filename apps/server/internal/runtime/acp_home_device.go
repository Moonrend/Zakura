// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
)

var errACPPrivateCreateRequired = errors.New("请升级 Runner 后重试，当前节点不支持在保留已有登录的前提下安全创建凭据。")

// A successful previous device attempt does not prove ownership of today's
// login. Even after preflight, only an exclusive create can publish a new one.
// The returned bool indicates that a remote write might still be outstanding.
func (h *handler) saveACPDeviceLogin(ctx context.Context, target acpDeviceTarget, auth []byte) (bool, error) {
	pending := false
	fs := acpManagedFS{login: true, device: true, profile: "codex", onMutate: func(active bool) { pending = active }}
	env, err := h.prepareACPFilesTracked(ctx, target.runner, target.exec, "codex", target.setup, "", fs)
	if err != nil {
		return pending, err
	}
	var ack struct {
		Created *bool `json:"created"`
		Atomic  bool  `json:"atomic"`
		Mode    int   `json:"mode"`
	}
	err = h.executionRemote(target.runner, target.exec).call(ctx, "host.fs.privateCreate", map[string]any{
		"spaceId": target.exec.spaceID, "path": strings.TrimPrefix(env["HOME"], "/workspace") + "/.codex/auth.json",
		"base64": base64.StdEncoding.EncodeToString(auth), "mode": 0600, "atomic": true,
	}, &ack)
	if err != nil || ack.Created == nil {
		return true, errors.New("device login creation unconfirmed")
	}
	if !*ack.Created {
		return false, fs.conflict(".codex/auth.json", "授权期间出现了已有登录，未覆盖")
	}
	if !ack.Atomic || ack.Mode != 0600 {
		return true, errors.New("secure device login creation unconfirmed")
	}
	return false, nil
}
