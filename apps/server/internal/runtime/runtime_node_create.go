package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/lib/pq"
	"github.com/mattn/go-sqlite3"
	"gorm.io/gorm"
)

// Error codes returned by device creation. The web maps them to one sentence.
const (
	codeRuntimeNodeNameRequired  = "runtime_node_name_required"
	codeRuntimeNodeSlugInvalid   = "runtime_node_slug_invalid"
	codeRuntimeNodeSlugTaken     = "runtime_node_slug_taken"
	codeRuntimeNodeCreateFailed  = "runtime_node_create_failed"
	codeRunnerListenerMissing    = "runner_listener_unconfigured"
	codeRuntimeNodeBound         = "runtime_node_bound"
	codeRuntimeNodeHasComputers  = "runtime_node_has_computers"
	codeRunnerDevReconnect       = "runner_install_dev_reconnect"
	codeRuntimeNodeInstallFailed = "runtime_node_install_failed"
)

var errRuntimeNodeSlugTaken = errors.New("设备标识已被占用，请换一个")
var errDevRunnerConnected = errors.New("dev device already connected with its original token")

const runtimeNodeSlugMax = 48

var runtimeNodeSlugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func runtimeNodeError(w http.ResponseWriter, status int, code, message string) {
	httpx.JSON(w, status, map[string]string{"code": code, "error": message})
}

// runtimeNodeSlugBase never returns "". Names without ASCII letters or digits
// (for example Chinese names) fall back to the device kind.
func runtimeNodeSlugBase(name, kind string) string {
	slug := slugify(name)
	if len(slug) > runtimeNodeSlugMax {
		slug = strings.Trim(slug[:runtimeNodeSlugMax], "-")
	}
	if slug != "" {
		return slug
	}
	if kind == "server" {
		return "server"
	}
	return "device"
}

func runtimeNodeSlugSuffix() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func isUniqueViolation(err error) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Code == "23505"
	}
	var liteErr sqlite3.Error
	if errors.As(err, &liteErr) {
		return liteErr.ExtendedCode == sqlite3.ErrConstraintUnique || liteErr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey
	}
	if err == nil {
		return false
	}
	message := err.Error()
	return errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(message, "UNIQUE constraint failed") || strings.Contains(message, "duplicate key value")
}

func isRuntimeNodeSlugConflict(err error) bool {
	if !isUniqueViolation(err) {
		return false
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Constraint == "runtime_nodes_tenant_id_slug_key" || strings.Contains(pqErr.Detail, "(tenant_id, slug)")
	}
	message := err.Error()
	return strings.Contains(message, "runtime_nodes.slug") || strings.Contains(message, "runtime_nodes_tenant_id_slug_key")
}

// insertRuntimeNode stores the row under a tenant-unique slug. An automatic
// slug gets a short random suffix on conflict; an explicit one is the caller's
// choice and reports errRuntimeNodeSlugTaken.
func (h *handler) insertRuntimeNode(ctx context.Context, rn *models.RuntimeNode, explicit bool) error {
	base := rn.Slug
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			rn.Slug = base + "-" + runtimeNodeSlugSuffix()
		}
		err := h.deps.Gorm.WithContext(ctx).Create(rn).Error
		if err == nil || !isRuntimeNodeSlugConflict(err) {
			return err
		}
		if explicit {
			return errRuntimeNodeSlugTaken
		}
		if attempt == 5 {
			return err
		}
	}
}

// Without a dedicated node listener no device can register or reach the hub.
// Local development is the exception: the loopback HTTP listener accepts
// runner tokens directly (see runnerIdentity).
func (h *handler) runnerEnrollmentUnavailable() bool {
	return !h.deps.DevHTTP && strings.TrimSpace(h.deps.RunnerURL) == ""
}

func (h *handler) devRunnerControlURL() (string, bool) {
	if !h.deps.DevHTTP || h.deps.DeviceIssuer != nil || h.deps.RunnerURL != "" {
		return "", false
	}
	control := strings.TrimRight(h.deps.PublicURL, "/")
	u, err := url.Parse(control)
	if err != nil || u.Scheme != "http" || u.User != nil || !transport.Loopback(u.Hostname()) || strings.ContainsAny(control, "?#\\ \t\r\n'") {
		return "", false
	}
	return control, true
}

// The command runs the agent from source against the loopback dev server.
// It is only produced when the server itself refuses non-loopback listeners.
func devRunnerCommand(control, id, kind, token string) string {
	return "cd apps/agent && ZAKURA_DEV_HTTP=1 ZAKURA_AGENT_TOKEN=" + shellQuote(token) +
		" go run ./cmd/zakura-agent -server " + shellQuote(control) + " -kind " + kind +
		` -data "$HOME/.zakura/dev-agents/"` + shellQuote(id)
}

// rotateDevRunnerToken issues a fresh loopback token for an offline,
// unmanaged dev device after a dev server restart dropped the cached one.
func (h *handler) rotateDevRunnerToken(ctx context.Context, tenant, id string) (string, error) {
	var row struct {
		TokenHash  string  `gorm:"column:token_hash"`
		Generation int64   `gorm:"column:connection_generation"`
		LastSeenAt *string `gorm:"column:last_seen_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("token_hash,connection_generation,last_seen_at").
		Where("tenant_id=? AND id=? AND status='offline' AND device_certificate='' AND install_nonce='' AND "+unmanagedDevice, tenant, id).
		Take(&row).Error; err != nil {
		return "", err
	}
	// Viewing never invalidates a credential a device has already used; the
	// developer restarts the agent with the original command instead.
	if row.Generation != 0 || row.LastSeenAt != nil {
		return "", errDevRunnerConnected
	}
	token, hash, err := newRunnerToken()
	if err != nil {
		return "", err
	}
	result := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").
		Where("tenant_id=? AND id=? AND token_hash=? AND status='offline' AND device_certificate='' AND install_nonce=''", tenant, id, row.TokenHash).
		UpdateColumns(map[string]any{"token_hash": hash, "updated_at": runtimeTimeString(h.store.now())})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", ErrConflict
	}
	runnerTokenCache.Store(id, token)
	return token, nil
}

func logRuntimeNodeError(message string, err error) {
	slog.Warn(message, "error", err)
}
