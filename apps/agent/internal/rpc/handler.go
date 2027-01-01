package rpc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Moonrend/Zakura/apps/agent/internal/desktop"
	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	"github.com/Moonrend/Zakura/apps/agent/internal/host"
	"github.com/Moonrend/Zakura/apps/agent/internal/sandbox"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/Moonrend/Zakura/apps/agent/internal/workspacestate"
	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
)

// LocalMenu keeps the headless executor independent of the AppKit backend.
type LocalMenu interface {
	DesktopEnabled() bool
	LocalUpdates() bool
	AllowsAutomatic() bool
	SetRequest(func())
	Receive(string, string, json.RawMessage)
}

type Handler struct {
	Menu             LocalMenu
	Kind             string
	desktop          *desktop.Controller
	StorageRoot      string
	workspaceState   workspacestate.Store
	jobs             *host.Registry
	sandboxJobs      *sandbox.Registry
	sandboxEnforced  bool
	ptys             map[string]*host.LiveStream
	workspaceStreams map[string]protocol.Binding
	acpShells        map[string]*protocol.Binding
	streamOwner      string
	mu               sync.Mutex
	migrationMu      sync.Mutex
}

func New(kind, storageRoot string) *Handler {
	stateRoot := os.Getenv("ZAKURA_AGENT_STATE_DIR")
	if stateRoot == "" {
		stateRoot = storageRoot
	}
	h := &Handler{
		Kind:             kind,
		StorageRoot:      storageRoot,
		workspaceState:   workspacestate.Store{StateRoot: stateRoot, DataRoot: storageRoot, VolumeName: os.Getenv("ZAKURA_WORKSPACE_VOLUME")},
		jobs:             host.NewRegistry(),
		sandboxJobs:      sandbox.NewRegistry(),
		sandboxEnforced:  sandboxEnforcement(os.Getenv("ZAKURA_SANDBOX_ENABLED")),
		ptys:             map[string]*host.LiveStream{},
		workspaceStreams: map[string]protocol.Binding{},
		streamOwner:      rand.Text(),
	}
	if kind == "computer" && !h.sandboxEnforced {
		h.desktop = desktop.Initialize()
	}
	return h
}

func (h *Handler) AttachMenu(menu LocalMenu) {
	if h.Kind == "computer" && !h.sandboxEnforced {
		h.Menu = menu
		h.desktop = desktop.WithConsent(menu.DesktopEnabled)
	}
}

// CloseStreams tears down interactive transports when their connection closes.
// Detached exec jobs intentionally remain available for receipt/poll recovery.
func (h *Handler) CloseStreams() {
	h.mu.Lock()
	streams := h.ptys
	h.ptys = map[string]*host.LiveStream{}
	h.workspaceStreams = map[string]protocol.Binding{}
	h.mu.Unlock()
	for _, stream := range streams {
		_ = stream.Close()
	}
}

func (h *Handler) finishStream(sess *host.LiveStream) {
	h.mu.Lock()
	delete(h.ptys, sess.ID)
	delete(h.workspaceStreams, sess.ID)
	h.mu.Unlock()
	_ = sess.Close()
	_ = sess.Wait()
}

func (h *Handler) workspace(spaceID string) string {
	return host.SpaceWorkspace(h.StorageRoot, spaceID)
}

func (h *Handler) Dispatch(ctx context.Context, msg Msg, send func(Msg)) {
	if err := ctx.Err(); err != nil {
		send(Err(msg.ID, err.Error()))
		return
	}
	if h.Kind == "computer" && (strings.HasPrefix(msg.Method, "docker.") || msg.Method == "workspace.resources.validate" || msg.Method == "workspace.removeLabeled") {
		send(Err(msg.ID, "直连电脑不提供容器服务，请选择 Docker 服务器"))
		return
	}
	if h.dispatchWorkspace(ctx, msg, send) {
		return
	}
	var err error
	var result any

	// Do not let an explicit isolation request silently use an unsupported
	// execution transport. Docker management is not the sandbox backend API.
	switch msg.Method {
	case "docker.create", "docker.run", "docker.start", "docker.exec", "docker.exec.start", "docker.attach", "docker.recreate", "docker.copy":
		requested, policyErr := h.sandboxRequested(msg.Params)
		if policyErr != nil {
			send(Err(msg.ID, policyErr.Error()))
			return
		}
		if requested {
			send(Err(msg.ID, "this execution method is unavailable in sandbox mode; use host.exec or host.exec.start"))
			return
		}
	case "sys.update", "host.fs.migration":
		if h.sandboxEnforced {
			send(Err(msg.ID, msg.Method+" is unavailable in sandbox mode"))
			return
		}
	}
	if err := h.checkContainerTarget(ctx, &msg); err != nil {
		send(Err(msg.ID, err.Error()))
		return
	}
	switch msg.Method {
	case "host.desktop":
		if h.Kind != "computer" || h.sandboxEnforced {
			err = desktop.ErrDenied
			break
		}
		result, err = h.desktop.Run(ctx, msg.Params)
	case "sandbox.policy":
		result = map[string]any{"enforced": h.sandboxEnforced, "defaultExecutionMode": map[bool]string{true: "sandbox", false: "host"}[h.sandboxEnforced], "hostModeIsolated": false, "sandbox": sandbox.Policy()}
	case "sys.info":
		var p struct {
			Light           bool `json:"light"`
			ACPCapabilities bool `json:"acpCapabilities"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		if p.ACPCapabilities {
			result = map[string]any{"capabilities": map[string]bool{"privateAtomicFS": true, "filesystemNoFollowStat": true, "privateCreateV1": true, "privateHomeV1": true, "managedReadV1": true, "acpShellV1": h.Kind == "server" && !h.sandboxEnforced, "acpProjectMountV2": h.Kind == "server" && docker.SupportsVolumeSubpath(ctx)}}
		} else if p.Light {
			result = sys.VersionInfo()
		} else {
			info := sys.Collect(h.Kind, h.StorageRoot)
			info.Capabilities["hostDesktop"] = h.desktop.Ready()
			if h.Menu != nil {
				info.Capabilities["nativeMenu"] = true
				info.Capabilities["autoUpdate"] = info.Capabilities["autoUpdate"] == true && h.Menu.LocalUpdates()
			}
			if (h.Kind == "server" || h.Kind == "computer") && !h.sandboxEnforced {
				_, identityErr := h.workspaceState.Identity(ctx)
				if identityErr == nil && h.workspaceState.VolumeName != "" {
					if !info.Docker.OK {
						identityErr = errors.New("docker unavailable")
					} else {
						identityErr = docker.VerifyWorkspaceVolume(ctx, h.workspaceState.VolumeName, h.StorageRoot)
					}
				}
				info.Capabilities["workspaceProtocolV2"] = identityErr == nil
			}
			info.StreamOwner = h.streamOwner
			result = info
		}
	case "sys.update":
		var p sys.UpdateParams
		if err = json.Unmarshal(msg.Params, &p); err != nil {
			break
		}
		var progress func(sys.UpdateProgress)
		if p.Automatic && h.Menu != nil && !h.Menu.AllowsAutomatic() {
			err = errors.New("自动更新未启用")
			break
		}
		if p.ProgressStream != "" {
			progress = func(event sys.UpdateProgress) {
				data, _ := json.Marshal(event)
				send(Msg{Type: "stream", Stream: p.ProgressStream, Chan: "progress", Data: base64.StdEncoding.EncodeToString(data)})
			}
		}
		result, err = sys.Apply(ctx, p, progress)
	case "host.fs.migration":
		result, err = h.workspaceMigration(ctx, msg.Params)
	case "host.fs.stat":
		result, err = h.fsStat(msg.Params)
	case "host.fs.list":
		result, err = h.fsList(msg.Params)
	case "host.fs.managedRead", "host.fs.reserveHome", "host.fs.checkHome":
		var p spacePath
		if err = decodeDockerCreate(msg.Params, &p); err == nil {
			var root string
			if root, err = h.resolveRoot(p); err == nil {
				if msg.Method == "host.fs.managedRead" {
					result, err = host.ReadManaged(root, p.Path)
				} else {
					result, err = host.PrivateHome(root, p.Path, msg.Method == "host.fs.reserveHome")
				}
			}
		}
	case "host.fs.read":
		result, err = h.fsRead(msg.Params)
	case "host.fs.write", "host.fs.privateCreate":
		result, err = h.fsWrite(msg.Params, msg.Method == "host.fs.privateCreate")
	case "host.fs.mkdir":
		result, err = h.fsMkdir(msg.Params)
	case "host.fs.remove":
		result, err = h.fsRemove(msg.Params)
	case "host.fs.rename":
		result, err = h.fsRename(msg.Params)
	case "host.exec":
		result, err = h.execWithPolicy(ctx, msg.Params, false)
	case "host.exec.start":
		result, err = h.execWithPolicy(ctx, msg.Params, true)
	case "host.exec.get":
		result, err = h.jobWithPolicy(msg.Params, false)
	case "host.exec.kill":
		result, err = h.jobWithPolicy(msg.Params, true)
	case "host.pty.start":
		if enabled, policyErr := h.sandboxRequested(msg.Params); policyErr != nil {
			err = policyErr
		} else if enabled {
			err = fmt.Errorf("interactive execution is unavailable in sandbox mode; use non-interactive sandbox execution")
		} else {
			result, err = h.ptyStart(msg.Params, send)
			if err == nil {
				result, err = executionResult(result, "host")
			}
		}
	case "host.pty.write":
		err = h.ptyWrite(ctx, msg.Params)
		result = map[string]bool{"ok": err == nil}
	case "host.pty.resize":
		err = h.ptyResize(msg.Params)
		result = map[string]bool{"ok": err == nil}
	case "host.pty.close":
		err = h.ptyClose(msg.Params)
		result = map[string]bool{"ok": true}
	case "docker.ping":
		result = docker.Probe()
	case "docker.pull":
		var p struct {
			Image          string `json:"image"`
			Platform       string `json:"platform"`
			ProgressStream string `json:"progressStream"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		var progress func(docker.PullEvent)
		if p.ProgressStream != "" {
			progress = func(event docker.PullEvent) {
				data, _ := json.Marshal(event)
				send(Msg{Type: "stream", Stream: p.ProgressStream, Chan: "progress", Data: base64.StdEncoding.EncodeToString(data)})
			}
		}
		err = docker.PullWithProgressPlatform(ctx, p.Image, p.Platform, progress)
		result = map[string]string{"image": p.Image}
	case "docker.create":
		result, err = h.dockerCreate(ctx, msg.Params)
	case "docker.create.status":
		result, err = h.dockerCreateStatus(ctx, msg.Params)
	case "docker.run":
		var spec docker.RunSpec
		_ = json.Unmarshal(msg.Params, &spec)
		result, err = docker.Run(ctx, spec)
	case "docker.start":
		var p struct {
			ID string `json:"id"`
		}
		if err = json.Unmarshal(msg.Params, &p); err == nil {
			result, err = docker.Start(ctx, p.ID)
		}
	case "docker.stop":
		var p struct {
			ID     string `json:"id"`
			Remove bool   `json:"remove"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		err = docker.Stop(ctx, p.ID, p.Remove)
		if err == nil && p.Remove {
			h.forgetACPShell(p.ID)
		}
		result = map[string]bool{"ok": err == nil}
	case "docker.inspect":
		var p struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		result, err = docker.Inspect(ctx, p.ID)
	case "docker.exec":
		result, err = h.dockerExec(ctx, msg.Params)
	case "docker.verifyWorkspaceMounts":
		result, err = h.verifyWorkspaceMounts(ctx, msg.Params)
	case "docker.logs":
		var p struct {
			ID   string `json:"id"`
			Tail int    `json:"tail"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		if p.Tail == 0 {
			p.Tail = 200
		}
		var logs string
		logs, err = docker.Logs(ctx, p.ID, p.Tail)
		result = map[string]string{"logs": logs}
	case "docker.copy":
		var p struct {
			Src  string `json:"src"`
			Dest string `json:"dest"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		err = docker.Copy(ctx, p.Src, p.Dest)
		result = map[string]bool{"ok": err == nil}
	case "docker.list":
		var p struct {
			Label string `json:"label"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		result, err = docker.List(ctx, p.Label)
	case "docker.images":
		var p struct {
			Images       []string `json:"images"`
			PresenceOnly bool     `json:"presenceOnly"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		if p.PresenceOnly {
			result = docker.ImagePresence(ctx, p.Images)
		} else {
			result = docker.InspectImages(ctx, p.Images)
		}
	case "docker.recreate":
		var p struct {
			Image string `json:"image"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		result, err = docker.RecreateStale(ctx, p.Image)
	case "docker.exec.start":
		result, err = h.dockerStdioStart(msg.Params, send)
	case "docker.attach":
		result, err = h.dockerAttach(msg.Params, send)
	case "docker.exec.write":
		err = h.ptyWrite(ctx, msg.Params)
		result = map[string]bool{"ok": err == nil}
	case "docker.exec.resize":
		err = h.ptyResize(msg.Params)
		result = map[string]bool{"ok": err == nil}
	case "docker.exec.close":
		err = h.ptyClose(msg.Params)
		result = map[string]bool{"ok": true}
	default:
		send(Err(msg.ID, "未知方法: "+msg.Method))
		return
	}
	if ctx.Err() != nil {
		switch msg.Method {
		case "host.pty.start", "docker.exec.start", "docker.attach":
			if value, ok := result.(map[string]any); ok {
				if id, ok := value["id"].(string); ok {
					raw, _ := json.Marshal(map[string]string{"id": id})
					_ = h.ptyClose(raw)
				}
			}
		}
		err = ctx.Err()
	}
	if err != nil {
		message := err.Error()
		if strings.HasPrefix(msg.Method, "host.fs.") {
			var p spacePath
			_ = json.Unmarshal(msg.Params, &p)
			if root, rootErr := h.resolveRoot(p); rootErr == nil {
				message = host.ScrubHostPathsInMessage(root, message)
			}
			message = host.ScrubHostPathsInMessage(h.StorageRoot, message)
		}
		if strings.HasPrefix(msg.Method, "host.exec") {
			message = host.ScrubHostPathsInMessage(h.StorageRoot, message)
		}
		send(Err(msg.ID, message))
		return
	}
	send(Ok(msg.ID, result))
	if update, ok := result.(sys.UpdateResult); ok {
		update.AfterReply()
	}
}

type spacePath struct {
	SpaceID string `json:"spaceId"`
	Path    string `json:"path"`
	Root    string `json:"root,omitempty"`
}

func (h *Handler) resolveRoot(p spacePath) (string, error) {
	if p.Root != "" {
		if h.sandboxEnforced {
			return "", fmt.Errorf("custom root is not allowed")
		}
		if strings.ContainsRune(p.Root, '\x00') {
			return "", fmt.Errorf("invalid root")
		}
		if h.Kind == "server" {
			return h.serverScopedRoot(p.Root)
		}
		return p.Root, nil
	}
	if h.sandboxEnforced {
		return h.sandboxRoot(p.SpaceID)
	}
	if p.SpaceID != "" {
		if err := host.ValidateSpaceID(p.SpaceID); err != nil {
			return "", err
		}
		return h.workspace(p.SpaceID), nil
	}
	return h.StorageRoot, nil
}

// serverScopedRoot permits server-node filesystem calls only when the supplied
// root stays inside the node's configured StorageRoot without traversing
// symlinks or internal workspace metadata directories.
func (h *Handler) serverScopedRoot(candidate string) (string, error) {
	if strings.TrimSpace(h.StorageRoot) == "" {
		return "", fmt.Errorf("custom root is not allowed")
	}
	storageAbs, err := filepath.Abs(h.StorageRoot)
	if err != nil {
		return "", fmt.Errorf("custom root is not allowed")
	}
	targetAbs, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("custom root is not allowed")
	}
	normBase := statefs.NormalizeDarwinSystemRoot(storageAbs)
	normTarget := statefs.NormalizeDarwinSystemRoot(targetAbs)
	rel, err := filepath.Rel(normBase, normTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("custom root is not allowed")
	}
	if rel == ".zakura-workspace" || strings.HasPrefix(rel, ".zakura-workspace"+string(filepath.Separator)) {
		return "", fmt.Errorf("custom root is not allowed")
	}
	resolvedBase, err := filepath.EvalSymlinks(normBase)
	if err != nil || statefs.NormalizeDarwinSystemRoot(resolvedBase) != normBase {
		return "", fmt.Errorf("custom root is not allowed")
	}
	if rel == "." {
		return storageAbs, nil
	}
	cur := normBase
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		info, statErr := os.Lstat(next)
		if errors.Is(statErr, os.ErrNotExist) {
			break
		}
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("custom root is not allowed")
		}
		cur = next
	}
	return filepath.Join(storageAbs, rel), nil
}

// Called after the filesystem operation has validated the path with Jail.
func (h *Handler) apiPathFor(root, path string) string {
	abs, err := host.Jail(root, path)
	if err != nil {
		return path
	}
	return host.WorkspacePath(root, abs)
}

func (h *Handler) fsStat(raw json.RawMessage) (any, error) {
	var p struct {
		spacePath
		NoFollow json.RawMessage `json:"noFollow"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p.spacePath)
	if err != nil {
		return nil, err
	}
	switch strings.TrimSpace(string(p.NoFollow)) {
	case "true":
		return host.Lstat(root, p.Path)
	case "", "false":
		return host.Stat(root, p.Path)
	default:
		return nil, fmt.Errorf("noFollow must be a boolean")
	}
}

func (h *Handler) fsList(raw json.RawMessage) (any, error) {
	var p spacePath
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p)
	if err != nil {
		return nil, err
	}
	ents, err := host.List(root, p.Path)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": h.apiPathFor(root, p.Path), "entries": ents}, nil
}

func (h *Handler) fsRead(raw json.RawMessage) (any, error) {
	var p struct {
		spacePath
		Max int64 `json:"max"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p.spacePath)
	if err != nil {
		return nil, err
	}
	if p.Max == 0 {
		p.Max = 8 << 20
	}
	b, err := host.ReadFile(root, p.Path, p.Max)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"path":    h.apiPathFor(root, p.Path),
		"content": string(b),
		"base64":  base64.StdEncoding.EncodeToString(b),
		"size":    len(b),
	}, nil
}

func (h *Handler) fsWrite(raw json.RawMessage, exclusive bool) (any, error) {
	var p struct {
		spacePath
		Content string  `json:"content"`
		Base64  string  `json:"base64"`
		Mode    *uint32 `json:"mode"`
		Atomic  *bool   `json:"atomic"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p.spacePath)
	if err != nil {
		return nil, err
	}
	var options map[string]json.RawMessage
	if err := json.Unmarshal(raw, &options); err != nil {
		return nil, err
	}
	_, modeSet := options["mode"]
	_, atomicSet := options["atomic"]
	secure := exclusive || modeSet || atomicSet
	if secure && (p.Mode == nil || *p.Mode != 0o600 || p.Atomic == nil || !*p.Atomic) {
		return nil, fmt.Errorf("secure writes require mode 0600 and atomic true")
	}
	data := []byte(p.Content)
	if p.Base64 != "" {
		var err error
		data, err = base64.StdEncoding.DecodeString(p.Base64)
		if err != nil {
			return nil, err
		}
	}
	if exclusive {
		return host.CreatePrivateFile(root, p.Path, data)
	}
	write := host.WriteFile
	if secure {
		write = host.WritePrivateFile
	}
	rev, err := write(root, p.Path, data)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"path": h.apiPathFor(root, p.Path), "ok": true, "revision": rev}
	if secure {
		result["mode"], result["atomic"] = 0o600, true
	}
	return result, nil
}

func (h *Handler) fsMkdir(raw json.RawMessage) (any, error) {
	var p spacePath
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p)
	if err != nil {
		return nil, err
	}
	if err := host.Mkdir(root, p.Path); err != nil {
		return nil, err
	}
	abs, err := host.Jail(root, p.Path)
	if err != nil {
		abs = root
	}
	return map[string]any{"path": h.apiPathFor(root, p.Path), "ok": true, "abs": abs}, nil
}

func (h *Handler) fsRemove(raw json.RawMessage) (any, error) {
	var p struct {
		spacePath
		Recursive bool `json:"recursive"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p.spacePath)
	if err != nil {
		return nil, err
	}
	if err := host.Remove(root, p.Path, p.Recursive); err != nil {
		return nil, err
	}
	return map[string]any{"path": h.apiPathFor(root, p.Path), "ok": true}, nil
}

func (h *Handler) fsRename(raw json.RawMessage) (any, error) {
	var p struct {
		spacePath
		OldPath string `json:"oldPath"`
		NewPath string `json:"newPath"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root, err := h.resolveRoot(p.spacePath)
	if err != nil {
		return nil, err
	}
	if err := host.Rename(root, p.OldPath, p.NewPath); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "path": h.apiPathFor(root, p.NewPath)}, nil
}

func (h *Handler) hostExec(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		host.ExecParams
		SpaceID string `json:"spaceId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root := h.StorageRoot
	if p.SpaceID != "" {
		if err := host.ValidateSpaceID(p.SpaceID); err != nil {
			return nil, err
		}
		root = h.workspace(p.SpaceID)
		_ = host.EnsureDir(root)
	}
	return host.RunContext(ctx, root, p.ExecParams)
}

func (h *Handler) hostExecStart(raw json.RawMessage) (any, error) {
	var p struct {
		host.ExecParams
		SpaceID string `json:"spaceId"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	root := h.StorageRoot
	if p.SpaceID != "" {
		if err := host.ValidateSpaceID(p.SpaceID); err != nil {
			return nil, err
		}
		root = h.workspace(p.SpaceID)
		_ = host.EnsureDir(root)
	}
	return h.jobs.Start(root, p.ExecParams)
}

func (h *Handler) hostExecGet(raw json.RawMessage) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &p)
	snap := h.jobs.Get(p.ID)
	if snap == nil {
		return nil, fmt.Errorf("job 不存在")
	}
	return snap, nil
}

func (h *Handler) hostExecKill(raw json.RawMessage) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &p)
	snap := h.jobs.Kill(p.ID)
	if snap == nil {
		return nil, fmt.Errorf("job 不存在")
	}
	return snap, nil
}

func (h *Handler) ptyStart(raw json.RawMessage, send func(Msg)) (any, error) {
	var p struct {
		host.ExecParams
		SpaceID            string `json:"spaceId"`
		AllowHostWorkspace bool   `json:"allowHostWorkspace"`
		Cols               int    `json:"cols"`
		Rows               int    `json:"rows"`
	}
	_ = json.Unmarshal(raw, &p)
	if p.SpaceID != "" && !p.AllowHostWorkspace {
		return nil, fmt.Errorf("space-scoped host terminals are disabled; migrate the workspace to container mode")
	}
	root := h.StorageRoot
	if p.SpaceID != "" {
		if err := host.ValidateSpaceID(p.SpaceID); err != nil {
			return nil, err
		}
		root = h.workspace(p.SpaceID)
		_ = host.EnsureDir(root)
	}
	sess, err := host.StartPty(root, p.ExecParams, p.Cols, p.Rows)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.ptys[sess.ID] = sess
	h.mu.Unlock()
	go func() {
		defer h.finishStream(sess)
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				send(Msg{
					Type:   "stream",
					Stream: sess.ID,
					Chan:   "stdout",
					Data:   base64.StdEncoding.EncodeToString(buf[:n]),
				})
			}
			if err != nil {
				if err != io.EOF && !strings.Contains(err.Error(), "file already closed") {
					send(Msg{Type: "stream", Stream: sess.ID, Chan: "stderr", Data: base64.StdEncoding.EncodeToString([]byte(err.Error()))})
				}
				send(Msg{Type: "stream", Stream: sess.ID, Chan: "exit"})
				return
			}
		}
	}()
	return map[string]any{"id": sess.ID, "mode": sess.Mode}, nil
}

func (h *Handler) ptyWrite(ctx context.Context, raw json.RawMessage) error {
	var p struct {
		ID     string `json:"id"`
		Base64 string `json:"base64"`
		Data   string `json:"data"`
	}
	_ = json.Unmarshal(raw, &p)
	h.mu.Lock()
	s := h.ptys[p.ID]
	h.mu.Unlock()
	if s == nil {
		return fmt.Errorf("pty 不存在")
	}
	b := []byte(p.Data)
	if p.Base64 != "" {
		var err error
		b, err = base64.StdEncoding.DecodeString(p.Base64)
		if err != nil {
			return err
		}
	}
	return s.WriteContext(ctx, b)
}

func (h *Handler) ptyResize(raw json.RawMessage) error {
	var p struct {
		ID   string `json:"id"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	_ = json.Unmarshal(raw, &p)
	h.mu.Lock()
	s := h.ptys[p.ID]
	h.mu.Unlock()
	if s == nil {
		return fmt.Errorf("pty 不存在")
	}
	return s.Resize(p.Cols, p.Rows)
}

func (h *Handler) ptyClose(raw json.RawMessage) error {
	var p struct {
		ID          string `json:"id"`
		StreamOwner string `json:"streamOwner"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.StreamOwner != "" && p.StreamOwner != h.streamOwner {
		return fmt.Errorf("stream executor changed; cleanup is unconfirmed")
	}
	h.mu.Lock()
	s := h.ptys[p.ID]
	delete(h.ptys, p.ID)
	delete(h.workspaceStreams, p.ID)
	h.mu.Unlock()
	if s != nil {
		return s.Close()
	}
	return nil
}

func (h *Handler) dockerStdioStart(raw json.RawMessage, send func(Msg)) (any, error) {
	var p struct {
		ID         string            `json:"id"`
		Command    []string          `json:"command"`
		WorkingDir string            `json:"workingDir"`
		Env        map[string]string `json:"env"`
		TTY        bool              `json:"tty"`
		Cols       int               `json:"cols"`
		Rows       int               `json:"rows"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.ID == "" || len(p.Command) == 0 {
		return nil, fmt.Errorf("id 与 command 必填")
	}
	var sess *host.LiveStream
	var err error
	if p.TTY {
		if p.Cols == 0 {
			p.Cols = 80
		}
		if p.Rows == 0 {
			p.Rows = 24
		}
		sess, err = host.StartDockerExecTTY(p.ID, p.Command, p.WorkingDir, p.Env, p.Cols, p.Rows)
	} else {
		sess, err = host.StartDockerExec(p.ID, p.Command, p.WorkingDir, p.Env)
	}
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.ptys[sess.ID] = sess
	h.mu.Unlock()
	go func() {
		defer func() {
			h.mu.Lock()
			delete(h.ptys, sess.ID)
			delete(h.workspaceStreams, sess.ID)
			h.mu.Unlock()
			_ = sess.Close()
		}()
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				send(Msg{Type: "stream", Stream: sess.ID, Chan: "stdout", Data: base64.StdEncoding.EncodeToString(buf[:n])})
			}
			if err != nil {
				code := sess.Wait()
				status, _ := json.Marshal(map[string]int{"exitCode": code})
				send(Msg{Type: "stream", Stream: sess.ID, Chan: "exit", Data: base64.StdEncoding.EncodeToString(status)})
				return
			}
		}
	}()
	return map[string]any{"id": sess.ID, "mode": sess.Mode}, nil
}

func (h *Handler) dockerAttach(raw json.RawMessage, send func(Msg)) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &p)
	if p.ID == "" {
		return nil, fmt.Errorf("id 必填")
	}
	sess, err := host.StartDockerAttach(p.ID)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.ptys[sess.ID] = sess
	h.mu.Unlock()
	go func() {
		defer h.finishStream(sess)
		buf := make([]byte, 4096)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				send(Msg{Type: "stream", Stream: sess.ID, Chan: "stdout", Data: base64.StdEncoding.EncodeToString(buf[:n])})
			}
			if err != nil {
				send(Msg{Type: "stream", Stream: sess.ID, Chan: "exit"})
				return
			}
		}
	}()
	return map[string]any{"id": sess.ID, "mode": sess.Mode}, nil
}

func (h *Handler) dockerExec(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID             string            `json:"id"`
		Command        []string          `json:"command"`
		WorkingDir     string            `json:"workingDir"`
		Env            map[string]string `json:"env"`
		Stdin          string            `json:"stdin"`
		MaxOutputBytes int               `json:"maxOutputBytes"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	out, errb, code, err := docker.ExecWithOptions(ctx, p.ID, p.Command, p.WorkingDir, p.Env, docker.ExecOptions{Stdin: p.Stdin, MaxOutputBytes: p.MaxOutputBytes})
	if err != nil {
		return nil, err
	}
	return map[string]any{"exitCode": code, "stdout": out, "stderr": errb}, nil
}
