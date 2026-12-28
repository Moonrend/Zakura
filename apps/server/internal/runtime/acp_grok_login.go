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
	if !ok || acpAdapterID(s.ID) != "grok" || s.Command != "" || s.ModelProvider == "zakura" || (s.SetupMode != "oauth" && s.SetupMode != "self") {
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
	if !nativeGrokAccount(profile) || live.containerID == "" || live.zakuraRouted || live.launchFingerprint != acpProfileFingerprint(profile) {
		return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: "Grok device sign-in requires a native Grok account profile. Check the authentication mode and reconnect."}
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
	if stopped, err := live.closeQuiesced(nil); !stopped {
		if err == nil {
			err = errACPCleanupUnconfirmed
		}
		logACPAuthFailure(live, "login cleanup", s.method, live.runner.nodeID, err, false)
		_ = lease.uncertain(errors.New("Grok sign-in writer shutdown unconfirmed"))
		return acpDevicePublic{Status: acpLoginUnknown, Code: acpAuthCodeUnknown}
	}
	if result.Status == acpLoginSuccess {
		if err := h.publishProtocolHome(ctx, live, token); err != nil {
			return acpLoginFailure(err)
		}
	}
	return result
}

func (h *handler) grokDeviceExchange(ctx context.Context, s *acpLoginSession, live *acpLiveRuntime, check func(context.Context) error) acpDevicePublic {
	auth, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	answer := make(chan error, 1)
	go func() {
		answer <- live.call(auth, "authenticate", map[string]any{"methodId": s.method}, nil)
	}()
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		h.awaitGrokLoginURL(auth, func(err error) {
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
			message := "Grok device sign-in interrupted; reconnect and retry"
			var rpc *acpRPCError
			if errors.As(err, &rpc) {
				message = rpc.Error()
			} else if acpAuthStep(err) == "_x.ai/auth/get_url" {
				message = "Grok did not offer a supported device sign-in link. Reconnect and retry."
			}
			return acpDevicePublic{Status: acpLoginError, Code: acpAuthCodeFailed, Error: message}
		}
	}
}
