package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type ImageStatus struct {
	Image        string `json:"image"`
	ID           string `json:"id,omitempty"`
	Digest       string `json:"digest,omitempty"`
	RunningStale bool   `json:"runningStale"`
	Error        string `json:"error,omitempty"`
}

func InspectImages(ctx context.Context, names []string) []ImageStatus {
	out := make([]ImageStatus, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		st := ImageStatus{Image: name}
		id, digest, err := imageID(ctx, name)
		if err != nil {
			st.Error = err.Error()
			out = append(out, st)
			continue
		}
		st.ID = id
		st.Digest = digest
		list, err := List(ctx, "")
		if err == nil {
			for _, c := range list {
				if !isZakura(c.Labels) {
					continue
				}
				if !imageRefMatch(c.Image, name) {
					continue
				}
				rawID, _ := containerImageID(ctx, c.DockerID)
				if rawID != "" && rawID != id {
					st.RunningStale = true
					break
				}
			}
		}
		out = append(out, st)
	}
	return out
}

// ImagePresence is intentionally independent of the running container inventory.
func ImagePresence(ctx context.Context, names []string) []ImageStatus {
	out := make([]ImageStatus, 0, len(names))
	for _, name := range names {
		if !ValidateArgToken(name) || ctx.Err() != nil {
			continue
		}
		id, digest, err := imageID(ctx, name)
		st := ImageStatus{Image: name, ID: id, Digest: digest}
		if err != nil {
			st.Error = err.Error()
		}
		out = append(out, st)
	}
	return out
}
func imageID(ctx context.Context, name string) (id, digest string, err error) {
	if !ValidateArgToken(name) {
		return "", "", fmt.Errorf("invalid image name")
	}
	cmd := CommandContext(ctx, "image", "inspect", name, "--format", "{{.Id}}\t{{json .RepoDigests}}")
	out, errOut, err := runDockerOutput(cmd)
	if err != nil {
		return "", "", fmt.Errorf("docker image inspect: %s", combineDockerError(out, errOut))
	}
	line := strings.TrimSpace(string(out))
	id, rest, _ := strings.Cut(line, "\t")
	var digests []string
	_ = json.Unmarshal([]byte(rest), &digests)
	if len(digests) > 0 {
		digest = digests[0]
	}
	return id, digest, nil
}

func containerImageID(ctx context.Context, idOrName string) (string, error) {
	cmd := CommandContext(ctx, "inspect", idOrName, "--format", "{{.Image}}")
	out, _, err := runDockerOutput(cmd)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func imageRefMatch(got, want string) bool {
	if got == want {
		return true
	}
	repo := func(s string) string {
		s = strings.Split(s, "@")[0]
		if i := strings.LastIndex(s, ":"); i > 0 && !strings.Contains(s[i+1:], "/") {
			return s[:i]
		}
		return s
	}
	return repo(got) == repo(want)
}

func isZakura(labels map[string]string) bool {
	for k := range labels {
		if strings.HasPrefix(k, "zakura.") {
			return true
		}
	}
	return false
}
