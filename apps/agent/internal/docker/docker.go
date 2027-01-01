package docker

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
)

// ErrUnavailable 本机没有可用的 Docker Engine / Desktop。
var ErrUnavailable = fmt.Errorf("本机未检测到 Docker。请安装 Docker Engine 或 Docker Desktop 后重试；文件与终端仍可使用，但 MCP / ACP 容器无法启动")

type Ping struct {
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

func dockerBin() string { return Binary() }

func runDockerOutput(cmd *exec.Cmd) (stdout, stderr []byte, err error) {
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

func combineDockerError(stdout, stderr []byte) string {
	msg := strings.TrimSpace(string(stderr))
	if out := strings.TrimSpace(string(stdout)); out != "" {
		if msg == "" {
			msg = out
		} else {
			msg += "\n" + out
		}
	}
	return msg
}

func Probe() Ping {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := CommandContext(ctx, "version", "--format", "{{.Server.Version}}")
	out, errOut, err := runDockerOutput(cmd)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return Ping{OK: false, Error: ErrUnavailable.Error()}
		}
		if ctx.Err() != nil {
			return Ping{OK: false, Error: "Docker 响应超时，请检查 Docker Engine / Desktop 是否已启动"}
		}
		detail := combineDockerError(out, errOut)
		if detail == "" {
			detail = err.Error()
		}
		return Ping{OK: false, Error: "Docker 不可用，请检查服务状态、当前 context 和访问权限：" + detail}
	}
	ver := strings.TrimSpace(string(out))
	if ver == "" {
		return Ping{OK: false, Error: "Docker 未返回服务端版本，请检查 Docker Engine / Desktop 是否已启动"}
	}
	return Ping{OK: true, Version: ver}
}

func Require() error {
	if p := Probe(); !p.OK {
		if p.Error == ErrUnavailable.Error() {
			return ErrUnavailable
		}
		return errors.New(p.Error)
	}
	return nil
}

type RunSpec struct {
	Resources  *protocol.Resources `json:"resources,omitempty"`
	ACPShell   bool                `json:"acpShell,omitempty"`
	Name       string              `json:"name"`
	Image      string              `json:"image"`
	Command    []string            `json:"command"`
	Env        map[string]string   `json:"env"`
	Labels     map[string]string   `json:"labels"`
	Ports      []Port              `json:"ports"`
	Volumes    []Volume            `json:"volumes"`
	Network    string              `json:"network"`
	WorkingDir string              `json:"workingDir"`
	Restart    string              `json:"restart"`
	Privileged bool                `json:"privileged"`
	StdinOpen  bool                `json:"stdinOpen"`
}

type Port struct {
	ContainerPort int    `json:"containerPort"`
	HostPort      int    `json:"hostPort,omitempty"`
	HostIP        string `json:"hostIp,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
}

type Volume struct {
	HostPath      string `json:"hostPath,omitempty"`
	VolumeName    string `json:"volumeName,omitempty"`
	ContainerPath string `json:"containerPath"`
	ReadOnly      bool   `json:"readOnly,omitempty"`
	VolumeSubpath string `json:"volumeSubpath,omitempty"`
	NoCopy        bool   `json:"noCopy,omitempty"`
}

type ContainerInfo struct {
	ImageID         string            `json:"imageId,omitempty"`
	ACPShellHealthy bool              `json:"acpShellHealthy,omitempty"`
	DockerID        string            `json:"dockerId"`
	Name            string            `json:"name"`
	Image           string            `json:"image"`
	Status          string            `json:"status"`
	Ports           []Port            `json:"ports"`
	Labels          map[string]string `json:"labels"`
}

func (v Volume) validate() error {
	if v.ContainerPath == "" || (v.VolumeName == "") == (v.HostPath == "") {
		return fmt.Errorf("mount requires one source and a container path")
	}
	for _, value := range []string{v.HostPath, v.VolumeName, v.ContainerPath, v.VolumeSubpath} {
		if strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("invalid mount path")
		}
	}
	if v.VolumeName == "" && (v.VolumeSubpath != "" || v.NoCopy) {
		return fmt.Errorf("volume options require a named volume")
	}
	if v.VolumeSubpath != "" && (strings.ContainsAny(v.VolumeSubpath, `\:`) || path.IsAbs(v.VolumeSubpath) || path.Clean(v.VolumeSubpath) != v.VolumeSubpath || v.VolumeSubpath == "." || v.VolumeSubpath == ".." || strings.HasPrefix(v.VolumeSubpath, "../")) {
		return fmt.Errorf("volume subpath must be a clean relative directory")
	}
	return nil
}

// --mount uses CSV, including escaping paths containing commas or quotes.
func volumeMountFlag(v Volume) string {
	if v.validate() != nil {
		return ""
	}
	kind, source := "volume", v.VolumeName
	if v.HostPath != "" {
		kind, source = "bind", strings.ReplaceAll(v.HostPath, `\`, "/")
	}
	fields := []string{"type=" + kind, "source=" + source, "target=" + v.ContainerPath}
	if v.VolumeSubpath != "" {
		fields = append(fields, "volume-subpath="+v.VolumeSubpath)
	}
	if v.NoCopy {
		fields = append(fields, "volume-nocopy")
	}
	if v.ReadOnly {
		fields = append(fields, "readonly")
	}
	var buffer strings.Builder
	writer := csv.NewWriter(&buffer)
	_ = writer.Write(fields)
	writer.Flush()
	return strings.TrimSuffix(buffer.String(), "\n")
}

func Pull(ctx context.Context, image string) error {
	return PullWithProgress(ctx, image, nil)
}

func Run(ctx context.Context, spec RunSpec) (ContainerInfo, error) {
	if spec.Resources != nil {
		return ContainerInfo{}, errors.New("resources require pinned workspace creation")
	}
	return run(ctx, spec, true)
}

// Create starts a new named container without replacing an existing container.
// A conflict or uncertain response must be reconciled by identity, never retried
// through Run, which retains legacy destructive replacement behavior.
func Create(ctx context.Context, spec RunSpec) (ContainerInfo, error) {
	if strings.TrimSpace(spec.Name) == "" {
		return ContainerInfo{}, fmt.Errorf("container name is required")
	}
	if strings.TrimSpace(spec.Image) == "" {
		return ContainerInfo{}, fmt.Errorf("image is required")
	}
	return run(ctx, spec, false)
}

const (
	defaultContainerPidsLimit = "512"
	defaultContainerMemory    = "4g"
	defaultContainerCPUs      = "2"
	defaultContainerLogSize   = "20m"
)

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// ValidateArgToken rejects empty values, flag-injection leading '-', whitespace, and NUL/control characters.
func ValidateArgToken(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && !hasControlOrSpace(s)
}

func validateEnvMap(env map[string]string) error {
	for k, v := range env {
		if k == "" || strings.ContainsAny(k, "=\x00\r\n") || hasControlOrSpace(k) || strings.ContainsRune(v, '\x00') {
			return fmt.Errorf("invalid environment variable")
		}
	}
	return nil
}

func validateLabelMap(labels map[string]string) error {
	for k, v := range labels {
		if k == "" || strings.ContainsAny(k, "=\x00\r\n") || hasControlOrSpace(k) || strings.ContainsRune(v, '\x00') {
			return fmt.Errorf("invalid container label")
		}
	}
	return nil
}

// acpShellVolumes: one whole-workspace mount, or up to four project-scoped
// mounts below /workspace (the project and the agent's managed home).
func acpShellVolumes(volumes []Volume) bool {
	if len(volumes) == 1 && volumes[0].ContainerPath == "/workspace" {
		return true
	}
	if len(volumes) == 0 || len(volumes) > 4 {
		return false
	}
	for _, v := range volumes {
		if !strings.HasPrefix(v.ContainerPath, "/workspace/") || v.ReadOnly {
			return false
		}
	}
	return true
}

func validateRunSpec(spec RunSpec) error {
	if spec.Resources != nil {
		if spec.Labels["zakura.purpose"] != "workspace" || spec.Labels["zakura.workspace-instance"] == "" {
			return errors.New("resources require a managed workspace")
		}
		if err := ValidateResources(*spec.Resources); err != nil {
			return err
		}
	}
	if !ValidateArgToken(spec.Image) {
		return fmt.Errorf("invalid container image")
	}
	if spec.Name != "" && !ValidateArgToken(spec.Name) {
		return fmt.Errorf("invalid container name")
	}
	if spec.ACPShell {
		if raw, err := hex.DecodeString(strings.TrimPrefix(spec.Image, "sha256:")); err != nil || len(raw) != 32 {
			return fmt.Errorf("invalid ACP image ID")
		}
	}
	if spec.ACPShell && spec.Network != "" && spec.Network != "none" && spec.Network != publicNetwork && spec.Network != "zakura-isolated-egress" {
		return fmt.Errorf("invalid ACP shell network")
	}
	if spec.ACPShell && (spec.Labels["zakura.purpose"] != "acp-adapter" || spec.Labels["zakura.acp-shell"] != "v1" || len(spec.Env) > 0 || len(spec.Command) > 0 || spec.Restart != "no" || !acpShellVolumes(spec.Volumes) || !strings.HasPrefix(spec.Image, "sha256:") || spec.StdinOpen || spec.Privileged || spec.WorkingDir != "/workspace" || len(spec.Ports) != 0) {
		return fmt.Errorf("invalid ACP shell configuration")
	}
	if spec.Privileged {
		return fmt.Errorf("privileged containers are not allowed")
	}
	if spec.Network != "" {
		if !ValidateArgToken(spec.Network) {
			return fmt.Errorf("invalid container network")
		}
		lowerNet := strings.ToLower(spec.Network)
		if lowerNet == "host" || strings.HasPrefix(lowerNet, "container:") || lowerNet == "ns" || strings.HasPrefix(lowerNet, "ns:") {
			return fmt.Errorf("host and container network sharing are not allowed")
		}
	}
	if spec.WorkingDir != "" && (strings.HasPrefix(spec.WorkingDir, "-") || hasControlChar(spec.WorkingDir)) {
		return fmt.Errorf("invalid working directory")
	}
	if spec.Restart != "" && !ValidateArgToken(spec.Restart) {
		return fmt.Errorf("invalid restart policy")
	}
	if err := validateEnvMap(spec.Env); err != nil {
		return err
	}
	if err := validateLabelMap(spec.Labels); err != nil {
		return err
	}
	for _, volume := range spec.Volumes {
		if err := volume.validate(); err != nil {
			return err
		}
	}
	return nil
}

func containerLimitEnv(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v != "" && ValidateArgToken(v) {
		return v
	}
	return fallback
}

func run(ctx context.Context, spec RunSpec, replace bool) (ContainerInfo, error) {
	for _, volume := range spec.Volumes {
		if err := volume.validate(); err != nil {
			return ContainerInfo{}, err
		}
	}
	if spec.Image == "" {
		return ContainerInfo{}, fmt.Errorf("image 不能为空")
	}
	if err := validateRunSpec(spec); err != nil {
		return ContainerInfo{}, err
	}
	if err := Require(); err != nil {
		return ContainerInfo{}, err
	}
	if replace && spec.ACPShell {
		return ContainerInfo{}, fmt.Errorf("ACP shell requires non-replacing create")
	}
	if _, reserved := spec.Labels[instanceLabel]; reserved {
		return ContainerInfo{}, errors.New("reserved Runner label")
	}
	if replace && spec.Name != "" {
		// Never remove an arbitrary container by a caller-supplied name.
		if previous, err := Inspect(ctx, spec.Name); err == nil && previous.Name == spec.Name && fullContainerID.MatchString(previous.DockerID) {
			if err := CommandContext(ctx, "rm", "-f", previous.DockerID).Run(); err != nil {
				return ContainerInfo{}, err
			}
		}
	}
	args := []string{
		"run", "-d",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges:true",
		"--ipc=none",
		"--pids-limit", containerLimitEnv("ZAKURA_CONTAINER_PIDS_LIMIT", defaultContainerPidsLimit),
		"--log-opt", "max-size=" + containerLimitEnv("ZAKURA_CONTAINER_LOG_MAX_SIZE", defaultContainerLogSize),
	}
	args = append(args, resourceArgs(spec.Resources)...)
	if spec.ACPShell {
		// PID 1 never sees adapter credentials. Restart between exclusive leases
		// kills every exec descendant and discards both private writable mounts.
		args = append(args, "--pull=never", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=256m", "--tmpfs", "/home/acp:rw,nosuid,nodev,size=64m", "--entrypoint", "/bin/sleep", "--stop-timeout=0")
	} else if spec.Labels["zakura.purpose"] == "acp-adapter" {
		// The server has a bounded cleanup window. Do not spend Docker's
		// default ten seconds waiting for a PID 1 that ignores SIGTERM.
		args = append(args, "--stop-timeout=1")
	}
	if spec.StdinOpen {
		args = append(args, "-i")
	}
	if spec.Name != "" {
		args = append(args, "--name", engineName(spec.Name))
	}
	if scope := instance(); scope != "" {
		args = append(args, "--label", instanceLabel+"="+scope)
	}
	restart := spec.Restart
	if restart == "" {
		restart = "unless-stopped"
	}
	args = append(args, "--restart", restart)
	if spec.WorkingDir != "" {
		args = append(args, "-w", spec.WorkingDir)
	}
	for k, v := range spec.Env {
		args = append(args, "-e", k+"="+v)
	}
	for k, v := range spec.Labels {
		args = append(args, "--label", k+"="+v)
	}
	var publish []string
	for _, p := range spec.Ports {
		proto := p.Protocol
		if proto == "" {
			proto = "tcp"
		}
		bind := fmt.Sprintf("%d/%s", p.ContainerPort, proto)
		if p.HostPort > 0 {
			if p.HostIP != "" {
				bind = fmt.Sprintf("%s:%d:%d/%s", p.HostIP, p.HostPort, p.ContainerPort, proto)
			} else {
				bind = fmt.Sprintf("%d:%d/%s", p.HostPort, p.ContainerPort, proto)
			}
		} else if p.HostIP != "" {
			bind = fmt.Sprintf("%s::%d/%s", p.HostIP, p.ContainerPort, proto)
		}
		publish = append(publish, "-p", bind)
	}
	var owner string
	if spec.Network == publicNetwork {
		var err error
		owner, err = createPublicNetwork(ctx, publish)
		if err != nil {
			return ContainerInfo{}, err
		}
		args = append(args, "--network", "container:"+owner)
	} else {
		if spec.Network != "" && spec.Network != "bridge" && spec.Network != "default" {
			args = append(args, "--network", spec.Network)
		}
		args = append(args, publish...)
	}
	for _, v := range spec.Volumes {
		if flag := volumeMountFlag(v); flag != "" {
			args = append(args, "--mount", flag)
		}
	}
	args = append(args, spec.Image)
	if spec.ACPShell {
		args = append(args, "infinity")
	} else {
		args = append(args, spec.Command...)
	}
	cmd := CommandContext(ctx, args...)
	// Keep stdout separate from stderr: on Apple Silicon (arm64), running a
	// linux/amd64 image prints a platform mismatch WARNING to stderr while
	// writing the container ID to stdout.
	out, errOut, err := runDockerOutput(cmd)
	if err != nil {
		if owner != "" && ctx.Err() == nil {
			removeNetworkOwner(owner)
		}
		return ContainerInfo{}, fmt.Errorf("docker run: %s", combineDockerError(out, errOut))
	}
	lines := strings.Fields(strings.TrimSpace(string(out)))
	if len(lines) == 0 {
		return ContainerInfo{}, fmt.Errorf("docker run: empty container ID")
	}
	id := lines[len(lines)-1]
	info, err := Inspect(ctx, id)
	if err == nil && owner != "" && len(publish) > 0 {
		// Docker records published ports on the namespace owner, not the
		// workload. The MCP bridge needs the allocated host port at creation.
		var network ContainerInfo
		network, err = Inspect(ctx, owner)
		info.Ports = network.Ports
	}
	return info, err
}

// Start resumes an existing container without replacing it or its bind mounts.
func Start(ctx context.Context, idOrName string) (ContainerInfo, error) {
	c, err := Inspect(ctx, idOrName)
	if err != nil {
		return ContainerInfo{}, err
	}
	idOrName = c.DockerID
	if err := resumePublicNetwork(ctx, idOrName); err != nil {
		return ContainerInfo{}, err
	}
	out, err := CommandContext(ctx, "start", idOrName).CombinedOutput()
	if err != nil {
		return ContainerInfo{}, fmt.Errorf("docker start: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return Inspect(ctx, idOrName)
}

func Stop(ctx context.Context, idOrName string, remove bool) error {
	c, err := Inspect(ctx, idOrName)
	if errors.Is(err, errContainerAbsent) {
		return nil
	}
	if err != nil {
		return err
	}
	idOrName = c.DockerID
	out, err := CommandContext(ctx, "stop", idOrName).CombinedOutput()
	if err != nil {
		if dockerContainerAbsent(out) {
			return nil
		}
		return fmt.Errorf("docker stop: %s: %w", strings.TrimSpace(string(out)), err)
	}
	if remove {
		owners := publicNetworkOwners(ctx, []string{idOrName})
		out, err = CommandContext(ctx, "rm", idOrName).CombinedOutput()
		if err != nil && !dockerContainerAbsent(out) {
			return fmt.Errorf("docker rm: %s: %w", strings.TrimSpace(string(out)), err)
		}
		for _, owner := range owners {
			removeNetworkOwner(owner)
		}
	}
	return nil
}

// StopRemoveAll stops the containers together (Docker stops them in
// parallel, each within its own stop timeout) and then removes them. The
// caller confirms the outcome with a fresh list.
func StopRemoveAll(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	refs := make([]string, len(ids))
	for i, id := range ids {
		refs[i] = engineRef(id)
	}
	rows, err := inspectContainers(ctx, refs)
	if err != nil {
		return err
	}
	for i, row := range rows {
		if _, ok := scopedContainer(row); !ok {
			return errForeignContainer
		}
		refs[i] = row.DockerID
	}
	ids = refs
	if out, err := CommandContext(ctx, append([]string{"stop"}, ids...)...).CombinedOutput(); err != nil && !dockerContainerAbsent(out) {
		return fmt.Errorf("docker stop: %s: %w", strings.TrimSpace(string(out)), err)
	}
	owners := publicNetworkOwners(ctx, ids)
	if out, err := CommandContext(ctx, append([]string{"rm"}, ids...)...).CombinedOutput(); err != nil && !dockerContainerAbsent(out) {
		return fmt.Errorf("docker rm: %s: %w", strings.TrimSpace(string(out)), err)
	}
	for _, owner := range owners {
		removeNetworkOwner(owner)
	}
	return nil
}

// Only Docker's explicit daemon not-found response proves absence. Timeouts,
// permission failures and unavailable engines must never authorize removal.
func dockerContainerAbsent(out []byte) bool {
	message := strings.TrimSpace(string(out))
	return strings.HasPrefix(message, "Error response from daemon: No such container:")
}

var errContainerAbsent = errors.New("container absent")
var errForeignContainer = errors.New("container belongs to another Runner")

func Inspect(ctx context.Context, idOrName string) (ContainerInfo, error) {
	if !ValidateArgToken(idOrName) {
		return ContainerInfo{}, fmt.Errorf("invalid container identity")
	}
	rows, err := inspectContainers(ctx, []string{engineRef(idOrName)})
	if err != nil {
		return ContainerInfo{}, err
	}
	container, ok := scopedContainer(rows[0])
	if !ok {
		return ContainerInfo{}, errForeignContainer
	}
	return container, nil
}

func inspectContainers(ctx context.Context, ids []string) ([]ContainerInfo, error) {
	for _, id := range ids {
		if !ValidateArgToken(id) {
			return nil, fmt.Errorf("invalid container identity")
		}
	}
	out, err := CommandContext(ctx, append([]string{"inspect"}, ids...)...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			message := strings.TrimSpace(string(exit.Stderr))
			if len(ids) == 1 && (message == "Error: No such object: "+ids[0] || message == "Error response from daemon: No such container: "+ids[0]) {
				return nil, fmt.Errorf("docker inspect: %s: %w", message, errContainerAbsent)
			}
			return nil, fmt.Errorf("docker inspect: %s", message)
		}
		return nil, err
	}
	var raw []struct {
		Id         string `json:"Id"`
		Image      string `json:"Image"`
		Path       string `json:"Path"`
		HostConfig struct {
			ReadonlyRootfs bool
			Tmpfs          map[string]string
		}
		Mounts []struct{ Type, Destination string }
		Name   string `json:"Name"`
		State  struct {
			Status string `json:"Status"`
		} `json:"State"`
		Config struct {
			Image  string            `json:"Image"`
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		NetworkSettings struct {
			Ports map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"Ports"`
		} `json:"NetworkSettings"`
	}
	if err := json.Unmarshal(out, &raw); err != nil || len(raw) != len(ids) {
		return nil, fmt.Errorf("docker inspect returned incomplete container data")
	}
	rows := make([]ContainerInfo, 0, len(raw))
	for _, c := range raw {
		if !ValidateArgToken(c.Id) {
			return nil, errors.New("docker inspect returned an invalid container ID")
		}
		info := ContainerInfo{
			ImageID:  c.Image,
			DockerID: c.Id,
			Name:     strings.TrimPrefix(c.Name, "/"),
			Image:    c.Config.Image,
			Status:   c.State.Status,
			Labels:   c.Config.Labels,
		}
		if c.Config.Labels["zakura.acp-shell"] == "v1" && c.State.Status == "running" && c.Image == c.Config.Image && c.Path == "/bin/sleep" && c.HostConfig.ReadonlyRootfs && c.HostConfig.Tmpfs["/tmp"] != "" && c.HostConfig.Tmpfs["/home/acp"] != "" {
			mounted, valid := false, true
			for _, mount := range c.Mounts {
				// A project-scoped shell mounts subpaths of /workspace instead.
				if mount.Destination == "/workspace" || strings.HasPrefix(mount.Destination, "/workspace/") {
					mounted = true
				} else if mount.Type != "tmpfs" {
					valid = false
				}
			}
			info.ACPShellHealthy = mounted && valid
		}
		for k, binds := range c.NetworkSettings.Ports {
			var cp int
			var proto string
			fmt.Sscanf(k, "%d/%s", &cp, &proto)
			p := Port{ContainerPort: cp, Protocol: proto}
			if len(binds) > 0 {
				fmt.Sscanf(binds[0].HostPort, "%d", &p.HostPort)
				p.HostIP = binds[0].HostIP
			}
			info.Ports = append(info.Ports, p)
		}
		rows = append(rows, info)
	}
	return rows, nil
}

func Exec(ctx context.Context, idOrName string, command []string, workdir string, env map[string]string) (stdout, stderr string, code int, err error) {
	return ExecWithOptions(ctx, idOrName, command, workdir, env, ExecOptions{})
}

func Logs(ctx context.Context, idOrName string, tail int) (string, error) {
	if !ValidateArgToken(idOrName) {
		return "", fmt.Errorf("invalid container identity")
	}
	if tail < 0 {
		tail = 200
	}
	if err := Require(); err != nil {
		return "", err
	}
	c, err := Inspect(ctx, idOrName)
	if err != nil {
		return "", err
	}
	args := []string{"logs", "--tail", fmt.Sprintf("%d", tail), c.DockerID}
	out, err := CommandContext(ctx, args...).CombinedOutput()
	return string(out), err
}

func Copy(ctx context.Context, src, dest string) error {
	if !ValidateArgToken(src) || !ValidateArgToken(dest) {
		return fmt.Errorf("invalid docker cp source or destination")
	}
	if err := Require(); err != nil {
		return err
	}
	for _, path := range []*string{&src, &dest} {
		ref, file, remote := strings.Cut(*path, ":")
		if !remote || filepath.IsAbs(*path) {
			continue
		}
		c, err := Inspect(ctx, ref)
		if err != nil {
			return err
		}
		*path = c.DockerID + ":" + file
	}
	out, err := CommandContext(ctx, "cp", src, dest).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker cp: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func List(ctx context.Context, label string) ([]ContainerInfo, error) {
	if err := Require(); err != nil {
		return nil, err
	}
	args := []string{"ps", "-a", "--format", "{{.ID}}"}
	if scope := instance(); scope != "" {
		args = append(args, "--filter", "label="+instanceLabel+"="+scope)
	}
	if label != "" {
		args = append(args, "--filter", "label="+label)
	}
	out, errOut, err := runDockerOutput(CommandContext(ctx, args...))
	if err != nil {
		return nil, fmt.Errorf("docker ps: %s", combineDockerError(out, errOut))
	}
	var list []ContainerInfo
	ids := strings.Fields(string(out))
	for len(ids) > 0 {
		batch := ids[:min(32, len(ids))]
		rows, err := inspectContainers(ctx, batch)
		if err != nil {
			return nil, fmt.Errorf("docker list incomplete (inspect %s): %w", strings.Join(batch, ", "), err)
		}
		for _, row := range rows {
			if c, ok := scopedContainer(row); ok {
				list = append(list, c)
			}
		}
		ids = ids[len(batch):]
	}
	return list, nil
}
