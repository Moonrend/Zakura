// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"strings"
	"time"
)

const grokAccountMethod = "grok.com"

func acpLoginTTLFor(method string) time.Duration {
	if method == grokAccountMethod {
		return 30 * time.Minute
	}
	return acpLoginLifetime
}

func nativeGrokAccount(profile map[string]any) bool {
	s, ok := profile["setup"].(acpSetup)
	if !ok || s.ModelProvider == "zakura" || (s.SetupMode != "oauth" && s.SetupMode != "self") {
		return false
	}
	env := acpStringMap(profile["env"])
	return strings.TrimSpace(env["XAI_API_KEY"]) == "" && strings.TrimSpace(env["GROK_API_KEY"]) == ""
}

// runGrokLogin runs in the principal-scoped login worker, never on the HTTP
// request. Grok's authenticate doesn't reply until web confirmation. Its
// account state is cached at initialize, so don't reopen a session on this
// process, even after an affirmative answer.
func (h *handler) runGrokLogin(ctx context.Context, key acpLoginScope, s *acpLoginSession, live *acpLiveRuntime, lease *workspaceLease, token string) acpDevicePublic {
	ctx, releaseOwner, err := h.watchACPAuthOwner(ctx, live.profileKey(), token)
	if err != nil {
		return acpLoginFailure(err)
	}
	defer releaseOwner()
	profile, err := h.acpProfile(ctx, key.tenant, key.agent, live.profileID)
	if err != nil {
		return acpLoginFailure(err)
	}
	// The extension belongs to the advertised method. A custom launch can
	// implement it over the same ACP transport without a registry container.
	if !nativeGrokAccount(profile) || live.zakuraRouted || live.launchFingerprint != acpProfileFingerprint(profile) {
		return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: "当前配置不支持账号登录，请检查认证方式和 API 密钥设置后重新连接。"}
	}
	finish, err := live.beginAuthentication(ctx, s.method)
	if err != nil {
		return acpLoginFailure(err)
	}
	defer finish()
	check := func(ctx context.Context) error {
		// The device window exceeds the workspace lease. Refresh the original
		// fenced lease, and stop the writer on revocation or loss of ownership.
		if err := lease.check(ctx); err != nil {
			return err
		}
		if err := h.validateACPTerminalAuthPrincipal(ctx, "user:"+key.user, key.tenant, key.space, key.agent); err != nil {
			return err
		}
		current, err := h.acpProfile(ctx, key.tenant, key.agent, live.profileID)
		if err != nil || live.retired.Load() || acpProfileFingerprint(current) != live.launchFingerprint {
			return errors.New("Grok profile changed during sign-in")
		}
		return nil
	}
	result := h.grokDeviceExchange(ctx, s, live, check)
	// A local cancellation (even $/cancel_request) does not stop Grok from
	// redeeming its code. Never park this container as a warm shell. Join
	// cleanup before releasing either claim, including on successful login.
	live.retired.Store(true)
	if err := live.closeAfterLogin(ctx, nil); err != nil {
		logACPAuthFailure(live, "login cleanup", s.method, live.runner.nodeID, err, false)
		if result.Status == acpLoginSuccess {
			return acpLoginFailure(err)
		}
	}
	if result.Status == acpLoginSuccess {
		if err := h.publishProtocolHome(ctx, live, token); err != nil {
			return acpLoginFailure(err)
		}
		result.Reconnect = true
	}
	return result
}

func (h *handler) grokDeviceExchange(ctx context.Context, s *acpLoginSession, live *acpLiveRuntime, check func(context.Context) error) acpDevicePublic {
	auth, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	answer := make(chan error, 1)
	go func() {
		answer <- live.authenticateRPC(auth, s.method, s)
	}()
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		h.awaitGrokLoginURL(auth, func(err error) {
			if acpMethodNotFound(err) {
				return // Optional extension. The standard authenticate RPC still owns the result.
			}
			cancel(&acpAuthStepError{Step: "_x.ai/auth/get_url", Err: err})
		}, live, s)
	}()
	tick := time.NewTicker(acpProtocolLockLease / 2)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			probe, stop := context.WithTimeout(auth, 5*time.Second)
			err := check(probe)
			stop()
			if err != nil {
				cancel(err)
			}
		case err := <-answer:
			cause := context.Cause(auth)
			definite := live.authOutcomeDefinite(auth, err)
			cancel(nil)
			<-probeDone
			if err == nil && cause == nil {
				return acpDevicePublic{Status: acpLoginSuccess}
			}
			if cause != nil {
				err = cause
			}
			if acpAuthStep(err) == "" {
				err = &acpAuthStepError{Step: "authenticate", Err: err}
			}
			logACPAuthFailure(live, "login", s.method, live.runner.nodeID, err, definite)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				result := acpLoginFailure(err)
				if acpAuthStep(err) == "_x.ai/auth/get_url" && errors.Is(err, context.DeadlineExceeded) {
					result.Error = "Grok did not provide a device link in time. Start sign-in again."
				}
				return result
			}
			message := "设备登录已中断，请重新登录或改用终端登录。"
			var rpc *acpRPCError
			if errors.As(err, &rpc) {
				message = rpc.Error()
			} else if acpAuthStep(err) == "_x.ai/auth/get_url" {
				message = "Agent 没有提供可用的设备授权链接，请改用终端登录。"
			}
			return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: message}
		}
	}
}
