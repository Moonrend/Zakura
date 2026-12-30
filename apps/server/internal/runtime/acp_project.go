// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

// acpSessionProject is the session's project directory under /workspace, or
// "" for none. Same acceptance rule as the ACP working directory.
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
// (at /workspace/<project>, the same path the file panel and Zakura tools
// use) plus the agent's managed home, so credentials stay durable and outside
// the project. A session without a project keeps the whole workspace (nil).
func acpWorkspaceSubpaths(project, home string) []string {
	if project == "" {
		return nil
	}
	managed, ok := strings.CutPrefix(home, "/workspace/")
	if !ok || managed == "" || managed == project || strings.HasPrefix(managed, project+"/") {
		return []string{project} // still confined; never widen the mount
	}
	return []string{project, managed}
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
	project, _ := strings.CutPrefix(workingDir, "/workspace/")
	var b strings.Builder
	b.WriteString("Zakura environment: ")
	switch {
	case workingDir == "/workspace" || project == "":
		b.WriteString("no project is selected; the whole workspace is available at /workspace.")
	case !acpPromptSafeProject.MatchString(project):
		b.WriteString("your working directory is the selected project under /workspace.")
	case confined:
		b.WriteString("you are working in the project \"" + project + "\" at /workspace/" + project + ". Only this directory of the workspace is available to you.")
	default:
		b.WriteString("you are working in the project \"" + project + "\" at /workspace/" + project + ".")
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
