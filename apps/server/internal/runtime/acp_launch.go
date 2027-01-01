// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func isACPImagePlatformMismatch(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "no matching manifest for") || strings.Contains(lower, "no match for platform in manifest")
}

func pullACPAdapterImage(ctx context.Context, runner *runnerSession, image, progressStream string) error {
	flight := &acpImageLookup{done: make(chan struct{})}
	if value, loaded := runner.acpPulls.LoadOrStore(image, flight); loaded {
		other := value.(*acpImageLookup)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-other.done:
			return other.err
		}
	}
	defer runner.acpPulls.Delete(image)
	defer close(flight.done)
	flight.err = dispatchACPImagePull(ctx, runner, image, progressStream)
	return flight.err
}

func dispatchACPImagePull(ctx context.Context, runner *runnerSession, image, progressStream string) error {
	params := map[string]any{"image": image}
	if progressStream != "" {
		params["progressStream"] = progressStream
	}
	err := runner.call(ctx, "docker.pull", params, nil)
	if err != nil && isACPImagePlatformMismatch(err) {
		retryParams := map[string]any{"image": image, "platform": "linux/amd64"}
		if progressStream != "" {
			retryParams["progressStream"] = progressStream
		}
		if retryErr := runner.call(ctx, "docker.pull", retryParams, nil); retryErr == nil {
			return nil
		} else {
			return retryErr
		}
	}
	return err
}

func ensureACPAdapterImage(ctx context.Context, runner *runnerSession, image string) error {
	probeCtx, cancelProbe := context.WithTimeout(ctx, 10*time.Second)
	present, probeErr := computerImagePresent(probeCtx, runner, image)
	cancelProbe()
	if probeErr == nil && present {
		return nil
	}
	return pullACPAdapterImage(ctx, runner, image, "")
}

type acpStartupKey struct{}
type acpImageKey struct {
	runner *runnerSession
	image  string
}
type acpImageLookup struct {
	done chan struct{}
	id   string
	err  error
}

// Only coalesce overlapping requests on this exact runner connection. Never
// memoize mutable tags or the result of starting an adapter.
func (m *acpRuntimeManager) resolveImage(ctx context.Context, r *runnerSession, image string) (string, error) {
	k := acpImageKey{r, image}
	m.mu.Lock()
	if other := m.images[k]; other != nil {
		m.mu.Unlock()
		defer acpPhase(ctx, "image.queue")()
		select {
		case <-other.done:
			return other.id, other.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if m.images == nil {
		m.images = make(map[acpImageKey]*acpImageLookup)
	}
	lookup := &acpImageLookup{done: make(chan struct{})}
	m.images[k] = lookup
	m.mu.Unlock()
	lookup.id, lookup.err = probeACPImage(ctx, r, image)
	m.mu.Lock()
	delete(m.images, k)
	close(lookup.done)
	m.mu.Unlock()
	return lookup.id, lookup.err
}

func probeACPImage(ctx context.Context, runner *runnerSession, image string) (string, error) {
	probeCtx, cancelProbe := context.WithTimeout(ctx, 10*time.Second)
	var statuses []computerImageStatus
	probeErr := runner.call(probeCtx, "docker.images", map[string]any{"images": []string{image}, "presenceOnly": true}, &statuses)
	cancelProbe()
	if probeErr != nil {
		return "", fmt.Errorf("image query: %w", probeErr)
	}
	for _, st := range statuses {
		if st.Image == image && st.Error != "" && !strings.Contains(strings.ToLower(st.Error), "no such image") && !strings.Contains(strings.ToLower(st.Error), "no such object") {
			return "", errors.New("cannot determine ACP adapter image presence")
		}
		if st.Image == image && st.ID != "" && st.Error == "" {
			return st.ID, nil
		}
	}
	return "", nil
}

func (h *handler) acpSpaceRunner(ctx context.Context, tenant, space string) (*runnerSession, *resolvedExecution, error) {
	computer, err := h.serverComputerRecord(ctx, tenant, space)
	if err != nil {
		return nil, nil, err
	}
	run, _ := ctx.Value(computerRunKey{}).(string)
	exec, err := h.resolveWorkspaceExecution(ctx, computer, run)
	if err != nil {
		return nil, nil, err
	}
	if exec.nodeID == "" {
		return nil, nil, errors.New("no runtime node bound to this space")
	}
	if err := h.authorizeContextLocalNode(ctx, tenant, exec.nodeID); err != nil {
		return nil, nil, err
	}
	runner, err := h.hub.get(exec.nodeID)
	return runner, exec, err
}

func (h *handler) probeSpaceACPCommand(ctx context.Context, tenant, space, command string) (map[string]any, error) {
	runner, exec, err := h.acpSpaceRunner(ctx, tenant, space)
	if err != nil {
		return nil, err
	}
	if exec.workspace != nil {
		return h.workspaceInstanceExec(ctx, exec, "", 30000, command, "--version")
	}
	s, err := h.store.GetSpace(ctx, tenant, space)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"spaceId": space, "command": []string{command, "--version"}, "workingDir": "/workspace"}
	method := "host.exec"
	if s.WorkspaceKind != "host" {
		obs, err := h.observeSpaceWorkspace(ctx, s)
		if err != nil {
			return nil, err
		}
		if obs.Container.DockerID == "" || obs.Container.Status != "running" {
			return nil, errors.New("workspace container is not running")
		}
		method = "docker.exec"
		params = map[string]any{"id": obs.Container.DockerID, "command": []string{command, "--version"}, "workingDir": "/workspace"}
	}
	result := map[string]any{}
	if err = runner.call(ctx, method, params, &result); err != nil {
		return result, err
	}
	if code, ok := result["exitCode"].(float64); ok && code != 0 {
		return result, fmt.Errorf("command exited %d", int(code))
	}
	return result, nil
}

func (h *handler) acpGatewayModels(ctx context.Context, tenant string, defaults ...cloudConfig) ([]acpGatewayModel, string, error) {
	inventory, err := h.gatewayModels(ctx, tenant)
	if err != nil {
		return nil, "", err
	}
	models := make([]acpGatewayModel, 0, len(inventory))
	preferred := ""
	if len(defaults) > 0 {
		preferred = defaults[0].Model
		// The public gateway listing deduplicates aliases. Add the pinned
		// deployment separately so adapters send its ID and see its limits.
		if id := defaults[0].ModelRouteID; id != "" {
			route, err := h.loadModelRouteForTenant(ctx, tenant, id)
			if err != nil || route.Capability != "chat" || route.Status != "ready" {
				return nil, "", errors.New("selected Space model route is unavailable")
			}
			rows, err := h.store.routesWithMetadata(ctx, tenant, []ModelRoute{route})
			if err != nil {
				return nil, "", err
			}
			if rows[0].Upstream["status"] != "ready" {
				return nil, "", errors.New("selected Space model upstream is unavailable")
			}
			inventory = append(inventory, gatewayModel{ID: id, Route: route, Metadata: rows[0].limits})
			preferred = id
		}
	}
	for _, item := range inventory {
		metadata := item.Metadata
		model := acpGatewayModel{ID: item.ID, Name: item.Route.Name}
		model.ContextLimit = inputWindow(metadata)
		model.OutputLimit = gwInt(metadata["outputLimit"])
		if value, ok := metadata["reasoning"].(bool); ok {
			model.Reasoning = &value
		}
		if value, ok := metadata["toolCall"].(bool); ok {
			model.ToolCall = &value
		}
		if value, ok := metadata["attachment"].(bool); ok {
			model.Attachment = &value
		}
		models = append(models, model)
	}
	return models, preferred, nil
}

// prepareACPFiles stores per-profile HOME beneath the server computer workspace,
// which is bind-mounted into adapter containers. Login state survives sessions;
// no host root or Docker socket is exposed to the adapter.
func (h *handler) requirePrivateAtomicFS(ctx context.Context, runner *runnerSession) error {
	var info struct {
		Capabilities struct {
			PrivateAtomicFS bool `json:"privateAtomicFS"`
		} `json:"capabilities"`
	}
	if err := runner.call(ctx, "sys.info", map[string]any{}, &info); err != nil {
		return err
	}
	if !info.Capabilities.PrivateAtomicFS {
		return errors.New("runtime node requires an update for secure credential writes")
	}
	return nil
}

func (h *handler) prepareACPFilesTracked(ctx context.Context, runner *runnerSession, exec *resolvedExecution, profileID string, setup acpSetup, preferredModel string, fs acpManagedFS) (map[string]string, error) {
	defer acpPhase(ctx, "profile.files")()
	binding := fs.binding
	if binding == nil || binding.profile != profileID || setup.ID != profileID {
		return nil, errors.New("invalid ACP profile or login identity")
	}
	// Legacy directories do not establish a user or device identity. Never
	// probe them for tokens or use them as an implicit fallback.
	if binding.candidate && !fs.preflight {
		if err := binding.reserve(ctx); err != nil {
			return nil, err
		}
	}
	home := binding.fs.home
	var models []acpGatewayModel
	if setup.ModelProvider == "zakura" {
		var defaults cloudConfig
		if preferredModel == "" && exec.spaceID != "" && strings.TrimSpace(setup.Managed["model"]) == "" {
			space, err := h.store.GetSpace(ctx, exec.computer.TenantID, exec.spaceID)
			if err != nil {
				return nil, err
			}
			defaults = parseCloudConfig(space.Config)
		}
		inventory, defaultModel, err := h.acpGatewayModels(ctx, exec.computer.TenantID, defaults)
		if err != nil {
			return nil, fmt.Errorf("cannot load gateway model inventory: %w", err)
		}
		models = inventory
		preferredModel = firstNonEmpty(preferredModel, defaultModel)
	}
	files, fileEnv := acpRuntimeFiles(home, setup, models, preferredModel)
	env := resolveACPLaunch(acpProfileForSetup(setup), setup).Env
	for key, value := range fileEnv {
		env[key] = value
	}
	if setup.ModelProvider == "zakura" && strings.TrimSpace(env["ZAKURA_MODEL"]) == "" {
		return nil, errors.New("ACP Zakura route has no model; select a model or configure the gateway inventory")
	}
	adapter := acpAdapterID(profileID)
	oauthEnv, err := acpNativeOAuthEnv(setup)
	if err != nil {
		return nil, err
	}
	for key, value := range oauthEnv {
		env[key] = value
	}
	for key, value := range acpProfileStorageEnv(profileID, home) {
		env[key] = value
	}
	if adapter == "claude-code" && setup.SetupMode == "api_key" {
		// Keep native account files out of the key-mode CLI's lookup path.
		env["CLAUDE_CONFIG_DIR"] = home + "/.zakura/claude-key"
		for _, name := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"} {
			if _, set := env[name]; !set {
				env[name] = "" // shadow any image default
			}
		}
	}
	remote := h.executionRemote(runner, exec)
	project := binding.fs
	project.launch, project.shell, project.onMutate = fs.launch, fs.shell, fs.onMutate
	project.preflight = fs.preflight
	project.requireReceipt, project.fresh = !binding.candidate, binding.candidate
	if err := project.reconcile(ctx, setup, files); err != nil {
		if !fs.preflight && !binding.candidate && errors.Is(err, errACPManagedConflict) {
			// Rebuild all paths and environment under a fresh server-reserved root.
			binding.candidate = true
			return h.prepareACPFilesTracked(ctx, runner, exec, profileID, setup, preferredModel, fs)
		}
		return nil, err
	}
	if fs.preflight {
		return env, nil
	}
	if len(files) == 0 {
		var result map[string]any
		fs.markMutating(true)
		dir := home
		if adapter == "codex" && env["CODEX_HOME"] == home+"/.codex" {
			dir = env["CODEX_HOME"]
		}
		if err := remote.call(ctx, "host.fs.mkdir", map[string]any{"spaceId": exec.spaceID, "path": strings.TrimPrefix(dir, "/workspace")}, &result); err != nil {
			return nil, err
		}
		fs.markMutating(false)
	}
	return env, nil
}

func (setup acpSetup) trustCursorWorkspace() bool {
	return acpAdapterID(setup.ID) == "cursor" && setup.Command == "" && setup.Managed["cursor_trust_workspace"] == "true"
}

func (h *handler) startACPContainer(ctx context.Context, runner *runnerSession, exec *resolvedExecution, sid string, setup acpSetup, image, workingDir string, env map[string]string, subpaths ...string) (string, error) {
	identity, _ := json.Marshal([]string{exec.computer.TenantID, exec.spaceID, sid, setup.ID, h.store.id()})
	digest := sha256.Sum256(identity)
	name := "zakura-acp-" + hex.EncodeToString(digest[:16])
	var created acpSidecarContainer
	params := map[string]any{
		"name": name, "image": image, "stdinOpen": true, "restart": "no",
		"workingDir": workingDir, "env": env,
		"labels": map[string]string{"zakura.purpose": "acp-adapter", "zakura.tenant": exec.computer.TenantID, "zakura.space": exec.spaceID, "zakura.computer": exec.computer.ID, "zakura.session": sid, acpInstanceLabel: acpProcessInstance},
	}
	if len(subpaths) > 0 {
		params["workspaceSubpaths"] = subpaths
	}
	// Cursor requires workspace trust separately from account login. Only a
	// manager's explicit opt-in adds this fixed argument to the image entrypoint.
	if setup.trustCursorWorkspace() {
		params["command"] = []string{"--trust"}
	}
	if ctx.Value(acpStandbyStartKey{}) != nil {
		params["labels"].(map[string]string)[acpStandbyLabel] = "v1" // for the orphan sweep
	}
	err := h.createWorkspaceSidecar(ctx, runner, exec, params, &created)
	if err != nil {
		return "", err
	}
	if created.DockerID == "" {
		return "", errors.New("runner returned no ACP adapter container id")
	}
	return created.DockerID, nil
}
