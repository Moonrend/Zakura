package runtime

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Use the installation paired with this server. A user-selected workspace
// node can be on another host and cannot own a platform-wide service.
func (h *handler) platformDockerRunner(ctx context.Context) (*runnerSession, error) {
	if h.nodeInstallation == nil {
		return nil, nil
	}
	var node string
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT n.id FROM node_installations i JOIN runtime_nodes n ON n.id=i.node_id AND n.tenant_id=i.tenant_id AND n.incarnation=i.node_incarnation WHERE i.id=? AND i.revoked=FALSE AND n.kind='server'`), h.nodeInstallation.ID).Scan(&node)
	if err != nil {
		return nil, err
	}
	return h.hub.get(node)
}
func deployServiceOnRunner(ctx context.Context, r *runnerSession, key, name, image string, env []string, mode, network string, port, hostPort int, force bool) (string, error) {
	var images []struct{ ID string }
	if err := r.call(ctx, "docker.images", map[string]any{"images": []string{image}}, &images); err != nil {
		return "", err
	}
	if force || len(images) == 0 || images[0].ID == "" {
		logPSProgress(key, "pull", "拉取镜像 "+image, "info", 15, "pulling")
		if err := r.call(ctx, "docker.pull", map[string]string{"image": image}, nil); err != nil {
			return "", err
		}
	}
	var existing []struct{ DockerID string }
	if err := r.call(ctx, "docker.list", map[string]string{"label": "com.zakura.platform-service=" + key}, &existing); err != nil {
		return "", err
	}
	for _, c := range existing {
		if err := r.call(ctx, "docker.stop", map[string]any{"id": c.DockerID, "remove": true}, nil); err != nil {
			return "", err
		}
	}
	vars := map[string]string{}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		vars[k] = v
	}
	spec := map[string]any{"name": name, "image": image, "env": vars, "labels": map[string]string{"com.zakura.platform-service": key}}
	if key == "searxng" {
		spec["volumes"] = []map[string]string{{"volumeName": "zakura-platform-searxng-settings", "containerPath": "/etc/searxng"}}
	}
	if mode == "network" {
		spec["network"] = network
	} else if port > 0 && hostPort > 0 {
		spec["ports"] = []map[string]any{{"containerPort": port, "hostPort": hostPort, "hostIp": "127.0.0.1"}}
	}
	var container struct{ DockerID string }
	// Platform services have an administrator-managed network of their own.
	err := r.callRPC(ctx, "docker.create", spec, &container)
	if err == nil && container.DockerID == "" {
		return "", errors.New("server node did not return a container ID")
	}
	return container.DockerID, err
}
func (h *handler) platformContainerAction(ctx context.Context, id, action string) (string, error) {
	r, err := h.platformDockerRunner(ctx)
	if err != nil {
		return "", err
	}
	if r == nil {
		method := http.MethodPost
		suffix := action + "?t=10"
		if action == "logs" {
			method = http.MethodGet
			suffix = "logs?stdout=true&stderr=true&tail=500"
		}
		raw, status, err := dockerCall(ctx, method, "/containers/"+id+"/"+suffix, nil)
		if err != nil {
			if action == "stop" && status == http.StatusNotFound {
				return "", nil
			}
			return string(raw), err
		}
		if action == "logs" {
			return demuxDockerLogs(raw), nil
		}
		return string(raw), nil
	}
	if action == "logs" {
		var out struct{ Logs string }
		err = r.call(ctx, "docker.logs", map[string]any{"id": id, "tail": 500}, &out)
		return out.Logs, err
	}
	params := map[string]string{"id": id}
	if err = r.call(ctx, "docker.stop", params, nil); err != nil {
		return "", err
	}
	if action == "restart" {
		err = r.call(ctx, "docker.start", params, nil)
	}
	return "", err
}
