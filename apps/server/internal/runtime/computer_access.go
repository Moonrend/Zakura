package runtime

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// Reason codes for a channel the conversation's computer cannot open. Empty
// means the channel is available to this user (a stopped workspace still has
// to be started first; that is state, not permission).
const (
	accessNoDisplay        = "computer_no_display"
	accessNoTerminal       = "computer_no_terminal"
	accessSessionRequired  = "computer_session_required"
	accessNotConfigured    = "workspace_not_configured"
	accessNodeMissing      = "workspace_node_missing"
	accessComputerNodeGone = "computer_unavailable"
	accessForbidden        = "permission_denied"
)

type computerAccessWorkspace struct {
	EnableComputer bool    `json:"enableComputer"`
	Status         string  `json:"status"`
	LastError      *string `json:"lastError"`
}

// computerAccess is what a member who can use the Space's chats may know about
// the computer a conversation runs on, and what they may do with it. It has no
// node, image, lease or credential details.
type computerAccess struct {
	ServerComputerID string `json:"serverComputerId"`
	ComputerID       string `json:"computerId"`
	ComputerName     string `json:"computerName"`
	Provider         string `json:"provider"`
	Server           bool   `json:"server"`
	CanManage        bool   `json:"canManage"`
	CanStart         bool   `json:"canStart"`
	CanOpenDesktop   bool   `json:"canOpenDesktop"`
	CanOpenTerminal  bool   `json:"canOpenTerminal"`
	StartReason      string `json:"startReason,omitempty"`
	DesktopReason    string `json:"desktopReason,omitempty"`
	TerminalReason   string `json:"terminalReason,omitempty"`
	// Fixed: the conversation cannot change computers (ACP runs on the server computer).
	Fixed     bool                     `json:"fixed,omitempty"`
	Workspace *computerAccessWorkspace `json:"workspace,omitempty"`
}

func (h *handler) workbenchSpace(w http.ResponseWriter, r *http.Request, session string) (string, bool) {
	p := principal(r)
	agentID := chi.URLParam(r, "id")
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
	if err != nil {
		statusErr(w, err)
		return "", false
	}
	if !computerScopeAllowed(p, agent.SpaceID, agentID) || httpx.AuthorizeResource(r.Context(), h.deps, p, agent.SpaceID, agentID) != nil {
		httpx.Error(w, 403, "computer scope denied")
		return "", false
	}
	if session != "" {
		if _, err = h.store.GetSession(r.Context(), p.TenantID, agentID, session); err != nil {
			statusErr(w, err)
			return "", false
		}
	}
	return agent.SpaceID, true
}

func (h *handler) getComputerAccess(w http.ResponseWriter, r *http.Request) {
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	space, ok := h.workbenchSpace(w, r, session)
	if !ok {
		return
	}
	draft := strings.TrimSpace(r.URL.Query().Get("computerId"))
	// A newly attached direct computer needs its Space directory and approval
	// before a display can be offered. Only an explicit draft choice prepares it.
	if r.Method == http.MethodPost {
		if session != "" || draft == "" {
			httpx.Error(w, http.StatusBadRequest, "draft computer required")
			return
		}
		if _, ok := h.prepareChatComputer(w, r, space, draft); !ok {
			return
		}
	}
	access, err := h.computerAccessFor(r.Context(), principal(r), space, session, draft)
	if err != nil {
		computerStatusError(w, err)
		return
	}
	httpx.JSON(w, 200, access)
}

// runtimeNodeState reports whether a node id points at a row this tenant may
// use. A missing row means the device was removed, not that it is offline.
func (h *handler) runtimeNodeState(ctx context.Context, p httpx.Principal, node string) (string, error) {
	if node == "" {
		return accessNotConfigured, nil
	}
	var count int64
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Where("id=? AND (tenant_id=? OR is_shared=TRUE)", node, p.TenantID).Count(&count).Error; err != nil {
		return "", err
	}
	if count == 0 {
		return accessNodeMissing, nil
	}
	if err := h.authorizeLocalNode(ctx, p, node); err != nil {
		if errors.Is(err, errLocalRunnerForbidden) {
			return accessForbidden, nil
		}
		return "", err
	}
	return "", nil
}

func (h *handler) computerAccessFor(ctx context.Context, p httpx.Principal, spaceID, session, draft string) (computerAccess, error) {
	space, err := h.store.GetSpace(ctx, p.TenantID, spaceID)
	if err != nil {
		return computerAccess{}, err
	}
	server, err := h.serverComputerRecord(ctx, p.TenantID, spaceID)
	if err != nil {
		return computerAccess{}, err
	}
	c := server
	fixed := h.isACPConversation(ctx, p.TenantID, session)
	if session != "" && !fixed {
		c, _, err = h.computerStore().SessionComputer(ctx, p.TenantID, spaceID, session)
	} else if session == "" && draft != "" {
		c, err = h.computerStore().Get(ctx, p.TenantID, spaceID, draft)
	}
	if err != nil {
		return computerAccess{}, err
	}
	access := computerAccess{ServerComputerID: server.ID, ComputerID: c.ID, ComputerName: c.Name, Provider: string(c.Provider), Server: c.IsServer(), CanManage: canManageComputers(p, spaceID), Fixed: fixed}
	if c.IsServer() {
		access.Workspace = &computerAccessWorkspace{EnableComputer: space.EnableComputer, Status: space.WorkspaceStatus, LastError: space.LastError}
		node := ""
		if space.RuntimeNodeID != nil {
			node = *space.RuntimeNodeID
		}
		nodeReason, err := h.runtimeNodeState(ctx, p, node)
		if err != nil {
			return computerAccess{}, err
		}
		switch {
		case !access.CanManage:
			access.StartReason = accessForbidden
		default:
			access.StartReason = nodeReason
		}
		access.TerminalReason = nodeReason
		if nodeReason == "" && space.WorkspaceKind == "host" {
			access.TerminalReason = accessNotConfigured
		}
		access.DesktopReason = access.TerminalReason
		if access.DesktopReason == "" && !space.EnableComputer {
			access.DesktopReason = accessNoDisplay
		}
	} else {
		access.StartReason = accessNotConfigured
		// Host screen permissions are live and can be revoked between requests.
		access.DesktopReason = accessNoDisplay
		if h.hostDisplayAvailable(ctx, c) {
			access.DesktopReason = ""
		}
		switch {
		case !computers.ProviderSupports(c.Provider, computers.PTY):
			access.TerminalReason = accessNoTerminal
		case c.SessionScoped() && session == "":
			access.TerminalReason = accessSessionRequired
		case c.RuntimeNodeID != "":
			reason, err := h.runtimeNodeState(ctx, p, c.RuntimeNodeID)
			if err != nil {
				return computerAccess{}, err
			}
			if reason == accessNodeMissing {
				reason = accessComputerNodeGone
			}
			access.TerminalReason = reason
		}
		if access.DesktopReason == "" {
			access.DesktopReason = access.TerminalReason
		}
	}
	access.CanStart = access.StartReason == ""
	access.CanOpenDesktop = access.DesktopReason == ""
	access.CanOpenTerminal = access.TerminalReason == ""
	return access, nil
}

// computerDesktopTicket never substitutes the Space desktop for an attached host.
func (h *handler) computerDesktopTicket(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	if !computerScopeAllowed(p, spaceID, "") || httpx.AuthorizeResource(r.Context(), h.deps, p, spaceID, "") != nil {
		httpx.Error(w, http.StatusForbidden, "computer scope denied")
		return
	}
	c, err := h.computerStore().Get(r.Context(), p.TenantID, spaceID, computerIDParam(r))
	if err != nil {
		computerStatusError(w, err)
		return
	}
	if !c.IsServer() {
		if h.hostDisplayAvailable(r.Context(), c) {
			h.issueComputerTicket(w, r, "desktop")
			return
		}
		writeComputerError(w, http.StatusConflict, accessNoDisplay, "this computer has no display", nil)
		return
	}
	h.issueSpaceWorkspaceTicket(w, r, "desktop")
}
