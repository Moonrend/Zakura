// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Zakura's projects live at /workspace/projects/<slug> (the file panel, the
// project API, git clones and Zakura's own runs). ACP uses the same place.
const acpProjectsDir = "/workspace/projects"

// acpProjectDir is the working directory of a session with project (or
// /workspace without one).
func acpProjectDir(project string) string {
	if project == "" {
		return "/workspace"
	}
	return acpProjectsDir + "/" + project
}

// acpProjectSubpath is the project's path relative to /workspace (the
// volume subpath an image-based adapter mounts).
func acpProjectSubpath(project string) string { return "projects/" + project }

// acpWorkingDirProject is the project of a working directory ("" for the
// whole workspace or anything outside /workspace/projects).
func acpWorkingDirProject(workingDir string) string {
	rest, ok := strings.CutPrefix(workingDir, acpProjectsDir+"/")
	if !ok {
		return ""
	}
	project, _, _ := strings.Cut(rest, "/")
	return project
}

// acpSessionProject is the session's project slug, or "" for none. Same
// acceptance rule as the ACP working directory.
func acpSessionProject(sess Session) string {
	if sess.Project == nil {
		return ""
	}
	project := strings.Trim(*sess.Project, "/")
	if project == "" || strings.Contains(project, "..") || strings.HasPrefix(*sess.Project, "/") {
		return ""
	}
	return project
}

// acpWorkspaceSubpaths is the single place that decides what an image-based
// ACP adapter mounts. A session with a project mounts only that project
// (at /workspace/projects/<project>, the same path the file panel and Zakura
// tools use) plus the agent's managed home, so credentials stay durable and
// outside the project. A session without a project keeps the whole workspace
// (nil).
func acpWorkspaceSubpaths(project, home string) []string {
	if project == "" {
		return nil
	}
	dir := acpProjectSubpath(project)
	managed, ok := strings.CutPrefix(home, "/workspace/")
	if !ok || managed == "" || managed == dir || strings.HasPrefix(managed, dir+"/") || strings.HasPrefix(dir, managed+"/") {
		return []string{dir} // still confined; never widen the mount
	}
	return []string{dir, managed}
}

// Why a session with a project still sees the whole workspace.
const (
	acpUnconfinedHost   = "host_workspace"         // host-mode Space: runs on the host
	acpUnconfinedCustom = "custom_command"         // imageless command in the workspace container
	acpUnconfinedRunner = "runner_update_required" // runner predates project mounts
	acpUnconfinedDocker = "docker_update_required" // Docker lacks safe volume subpaths (Engine 26)
)

func acpConfinementState(state map[string]any, project string, confined bool, reason string) {
	state["confined"] = confined
	delete(state, "confinedReason")
	if !confined && project != "" && reason != "" {
		state["confinedReason"] = reason
	}
	if project != "" {
		state["project"] = project
	} else {
		delete(state, "project")
	}
}

var acpPromptSafeProject = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// acpSystemPrompt is fixed, trusted text for session setup (append mode). It
// never contains user or transcript content; only a slug-shaped project name.
func acpSystemPrompt(workingDir string, confined, tools bool) string {
	project := acpWorkingDirProject(workingDir)
	var b strings.Builder
	b.WriteString("Zakura environment: ")
	switch {
	case workingDir == "/workspace" || project == "":
		b.WriteString("no project is selected; the whole workspace is available at /workspace.")
	case !acpPromptSafeProject.MatchString(project):
		b.WriteString("your working directory is the selected project under /workspace/projects.")
	case confined:
		b.WriteString("you are working in the project \"" + project + "\" at " + acpProjectDir(project) + ". Only this directory of the workspace is available to you.")
	default:
		b.WriteString("you are working in the project \"" + project + "\" at " + acpProjectDir(project) + ".")
	}
	if tools {
		b.WriteString(" Files outside it, the desktop and the browser of the main computer are reached through the `zakura` MCP tools. Those tools may need the user's approval before they run.")
	}
	return b.String()
}

// verifyACPWorkspaceMounts asks the runner to confirm, inside the started
// container, that each /workspace/<subpath> is that directory. Docker refuses
// subpaths that leave the volume but follows a link to a sibling inside it.
func verifyACPWorkspaceMounts(ctx context.Context, runner *runnerSession, containerID string, subpaths []string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var ack struct {
		OK bool `json:"ok"`
	}
	if err := runner.call(ctx, "docker.verifyWorkspaceMounts", map[string]any{"id": containerID, "subpaths": subpaths}, &ack); err != nil {
		if strings.Contains(err.Error(), "workspace subpath") {
			return err
		}
		return errors.New("workspace subpath verification failed: " + err.Error())
	}
	if !ack.OK {
		return errors.New("workspace subpath verification failed")
	}
	return nil
}

// acpProjectUnavailableError is a project directory that cannot be used. It
// is raised before any container or process exists: a definitive failure.
type acpProjectUnavailableError struct{ err error }

func (e acpProjectUnavailableError) Error() string {
	return "workspace subpath unavailable: " + e.err.Error()
}
func (e acpProjectUnavailableError) Unwrap() error { return e.err }

// acpCreateRefusedBeforeEffect recognizes the runner's answers to a
// container create that it refused while validating the request, before it
// records any effect (workspace subpath checks run first).
func acpCreateRefusedBeforeEffect(err error) bool {
	return err != nil && strings.Contains(err.Error(), "workspace subpath")
}

// prepareACPProjectDir makes sure /workspace/projects/<project> is a real
// directory, creating it through the workspace binding when missing. It
// returns a legacy /workspace/<project> directory (one that ACP agents used
// before) when that one has content and the project directory had none, so
// the UI can say where the earlier files are. Nothing is moved.
func prepareACPProjectDir(ctx context.Context, remote *remoteWorkspace, project string) (string, error) {
	if project == "" || remote == nil {
		return "", nil
	}
	unavailable := func(err error) error { return acpProjectUnavailableError{err} }
	stat := func(target string) (runnerFSEntry, bool, error) {
		params, err := remote.pathParams(target)
		if err != nil {
			return runnerFSEntry{}, false, err
		}
		params["noFollow"] = true
		var entry runnerFSEntry
		if err := remote.call(ctx, "host.fs.stat", params, &entry); err != nil {
			if acpFSMissing(err) {
				return runnerFSEntry{}, false, nil
			}
			return runnerFSEntry{}, false, err
		}
		return entry, true, nil
	}
	realDir := func(e runnerFSEntry) bool { return e.IsDir && strings.HasPrefix(e.Mode, "d") }
	empty := func(target string) bool {
		_, entries, err := remote.list(ctx, target)
		return err == nil && len(entries) == 0
	}
	dir := "/" + acpProjectSubpath(project)
	entry, exists, err := stat(dir)
	if err != nil {
		return "", err // e.g. the runner is offline; nothing was changed
	}
	hadContent := exists && realDir(entry) && !empty(dir)
	if !exists {
		for _, target := range []string{"/projects", dir} {
			if parent, ok, err := stat(target); err != nil {
				return "", err
			} else if ok && !realDir(parent) {
				return "", unavailable(fmt.Errorf("workspace subpath %q is not a real directory", strings.TrimPrefix(target, "/")))
			} else if ok {
				continue
			}
			params, err := remote.pathParams(target)
			if err != nil {
				return "", unavailable(err)
			}
			if err := remote.call(ctx, "host.fs.mkdir", params, nil); err != nil {
				return "", unavailable(err)
			}
		}
		if entry, exists, err = stat(dir); err != nil || !exists {
			return "", unavailable(fmt.Errorf("workspace subpath %q could not be created", strings.TrimPrefix(dir, "/")))
		}
	}
	if !realDir(entry) {
		return "", unavailable(fmt.Errorf("workspace subpath %q is not a real directory", strings.TrimPrefix(dir, "/")))
	}
	legacy := ""
	if !hadContent {
		if old, ok, err := stat("/" + project); err == nil && ok && realDir(old) && !empty("/"+project) {
			legacy = "/workspace/" + project
		}
	}
	return legacy, nil
}

// acpFSMissing recognizes a runner's "no such file" answer.
func acpFSMissing(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "no such file") || strings.Contains(text, "not found") || strings.Contains(text, "does not exist") || strings.Contains(text, "absent")
}
