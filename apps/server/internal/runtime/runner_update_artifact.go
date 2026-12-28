package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
)

func validRunnerUpdate(target, digest string) bool {
	decoded, err := hex.DecodeString(strings.TrimSpace(digest))
	return err == nil && len(decoded) == sha256.Size && transport.ValidDownload(target)
}

var runnerPlatformPart = regexp.MustCompile(`^[a-z0-9]+$`)

// Only per-server services opt in. Compose and foreground binaries retain
// their own lifecycle. Use the same authenticated update and digest check as
// manual upgrades, and throttle failures across reconnects.
func (h *handler) autoUpdateRunner(s *runnerSession) {
	info := s.info.Load()
	var caps struct {
		AutoUpdate bool `json:"autoUpdate"`
	}
	if s.installation != "" || info == nil || info.Version == "" || json.Unmarshal(info.Capabilities, &caps) != nil || !caps.AutoUpdate {
		return
	}
	raw, err := os.ReadFile(filepath.Join(runnerBinaryDir(), "VERSION"))
	version := strings.TrimSpace(string(raw))
	if err != nil || version == "" || version == "dev" || version == info.Version || len(version) == 7 && len(info.Version) == 40 && strings.HasPrefix(info.Version, version) {
		return
	}
	now := h.store.now().UnixMilli()
	job := runnerUpdateJob{ID: h.store.id(), NodeID: s.nodeID, Phase: "queued", StartedAt: now, UpdatedAt: now, Version: version}
	runnerUpdateJobs.Lock()
	defer runnerUpdateJobs.Unlock()
	for id, previous := range runnerUpdateJobs.values {
		if previous.NodeID != s.nodeID {
			continue
		}
		if previous.FinishedAt == nil || now-previous.UpdatedAt < (15*time.Minute).Milliseconds() {
			return
		}
		if previous.automatic {
			delete(runnerUpdateJobs.values, id)
		}
	}
	job.automatic = true
	runnerUpdateJobs.values[job.ID] = job
	go h.runRunnerUpdate(h.deps.RunContext(), s, job, "", "", "", 0)
}

func (h *handler) binaryTicket(platform, arch, expires string) string {
	mac := hmac.New(sha256.New, h.deps.Secret)
	fmt.Fprintf(mac, "runner-artifact-v1/%s/%s/%s", platform, arch, expires)
	return hex.EncodeToString(mac.Sum(nil))
}
func (h *handler) authorizedBinaryTicket(r *http.Request, platform, arch string) bool {
	q := r.URL.Query()
	expires := q.Get("expires")
	until, err := strconv.ParseInt(expires, 10, 64)
	return len(h.deps.Secret) > 0 && err == nil && until > h.store.now().Unix() && hmac.Equal([]byte(q.Get("ticket")), []byte(h.binaryTicket(platform, arch, expires)))
}
func (h *handler) bundledRunnerUpdate(ctx context.Context, s *runnerSession) (string, string, error) {
	var info struct{ GOOS, GOARCH string }
	if err := s.call(ctx, "sys.info", map[string]bool{"light": true}, &info); err != nil {
		return "", "", err
	}
	if !runnerPlatformPart.MatchString(info.GOOS) || !runnerPlatformPart.MatchString(info.GOARCH) {
		return "", "", errors.New("代理未报告有效的操作系统和架构")
	}
	f, err := os.Open(runnerBinaryPath(info.GOOS, info.GOARCH))
	if err != nil {
		return "", "", fmt.Errorf("读取 %s/%s 代理升级包: %w", info.GOOS, info.GOARCH, err)
	}
	defer f.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return "", "", err
	}
	expires := strconv.FormatInt(h.store.now().Add(15*time.Minute).Unix(), 10)
	q := url.Values{"ticket": {h.binaryTicket(info.GOOS, info.GOARCH, expires)}, "expires": {expires}}
	base := h.deps.PublicURL
	if h.deps.NodeUpdateURL != "" && h.nodeInstallation != nil {
		var managed bool
		if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT EXISTS(SELECT 1 FROM node_installations WHERE id=? AND node_id=? AND revoked=FALSE)`), h.nodeInstallation.ID, s.nodeID).Scan(&managed); err != nil {
			return "", "", err
		}
		if managed {
			base = h.deps.NodeUpdateURL
		}
	}
	return strings.TrimRight(base, "/") + "/api/runtime-nodes/agent-binaries/" + info.GOOS + "/" + info.GOARCH + "?" + q.Encode(), hex.EncodeToString(hash.Sum(nil)), nil
}
func (h *handler) waitForRunnerDigest(ctx context.Context, id, sha string) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待代理重新连接并验证运行版本: %w", ctx.Err())
		case <-ticker.C:
		}
		s, err := h.hub.get(id)
		if err != nil {
			continue
		}
		var info struct{ SHA256, UpdateError string }
		probe, cancel := context.WithTimeout(ctx, 4*time.Second)
		err = s.call(probe, "sys.info", map[string]bool{"light": true}, &info)
		cancel()
		if err == nil {
			if strings.EqualFold(info.SHA256, sha) {
				return nil
			}
			if info.UpdateError != "" {
				return errors.New(info.UpdateError)
			}
		}
	}
}
