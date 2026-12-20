package runtime

import (
	"context"
	"errors"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
)

// remoteAgentComputerProvider binds a persistent host-mode computer runtime to
// a tenant-owned, non-shared zakura-agent node without requiring Docker. Files
// and working directories are isolated under <storageRoot>/computers/<runtimeID>/workspace.
type remoteAgentComputerProvider struct {
	h *handler
}

var _ computers.CreationProvider = remoteAgentComputerProvider{}

func remoteAgentExternalID(nodeID, runtimeID string) string {
	return "remote_agent:" + nodeID + ":" + runtimeID
}

func (p remoteAgentComputerProvider) runner(ctx context.Context, r computers.Runtime, create bool) (*runnerSession, string, string, error) {
	target := computers.Target{TenantID: r.TenantID, SpaceID: r.SpaceID, ComputerID: r.ComputerID, RuntimeID: r.ID, Incarnation: r.Incarnation}
	actual, err := p.h.computerStore().GetRuntime(ctx, target)
	if err != nil {
		return nil, "", "", err
	}
	if r.CreateOperationID == "" || actual.CreateOperationID != r.CreateOperationID || actual.ExternalID != "" ||
		(actual.State != computers.Creating && (create || actual.State != computers.Unknown)) {
		return nil, "", "", computers.ErrTransitionConflict
	}
	var nodeID, storageRoot string
	err = p.h.deps.DB.QueryRowContext(ctx, p.h.deps.Rebind(`SELECT n.id, COALESCE(n.storage_root,'') FROM computers c
 JOIN runtime_nodes n ON n.id=c.runtime_node_id AND n.tenant_id=c.tenant_id AND n.is_shared=FALSE
 JOIN computer_creation_approvals a ON a.runtime_id=? AND a.create_operation_id=?
 WHERE c.tenant_id=? AND c.space_id=? AND c.id=? AND c.provider='remote_agent' AND n.kind<>'local'`), r.ID, r.CreateOperationID, r.TenantID, r.SpaceID, r.ComputerID).Scan(&nodeID, &storageRoot)
	if err != nil {
		return nil, "", "", err
	}
	if err := p.h.authorizeContextLocalNode(ctx, r.TenantID, nodeID); err != nil {
		return nil, "", "", err
	}
	if p.h.hub == nil {
		return nil, "", "", computers.ErrProviderUnavailable
	}
	session, err := p.h.hub.get(nodeID)
	if err != nil {
		return nil, "", "", err
	}
	var policy struct {
		Enforced bool `json:"enforced"`
	}
	if policyErr := session.call(ctx, "sandbox.policy", map[string]any{}, &policy); policyErr != nil {
		legacyUnsupported := strings.Contains(policyErr.Error(), "未知方法: sandbox.policy") || strings.Contains(policyErr.Error(), "unknown method: sandbox.policy")
		if !legacyUnsupported {
			return nil, "", "", policyErr
		}
	} else if policy.Enforced {
		return nil, "", "", errors.New("sandbox-enforced runtime node does not allow remote_agent host computers")
	}
	if strings.TrimSpace(storageRoot) == "" {
		var info struct {
			StorageRoot string `json:"storageRoot"`
		}
		if err := session.call(ctx, "sys.info", map[string]any{}, &info); err != nil {
			return nil, "", "", err
		}
		storageRoot = info.StorageRoot
	}
	if strings.TrimSpace(storageRoot) == "" {
		return nil, "", "", errors.New("runtime node has no storage root")
	}
	return session, nodeID, storageRoot, nil
}

func (p remoteAgentComputerProvider) Create(ctx context.Context, r computers.Runtime) (computers.CreationResult, error) {
	runner, nodeID, storageRoot, err := p.runner(ctx, r, true)
	if err != nil {
		return computers.CreationResult{}, err
	}
	root, err := computerRoot(ctx, runner, storageRoot, r.ID)
	if err != nil {
		return computers.CreationResult{}, err
	}
	return computers.CreationResult{ExternalID: remoteAgentExternalID(nodeID, r.ID), RootPath: root}, nil
}

func (p remoteAgentComputerProvider) Find(ctx context.Context, r computers.Runtime) (computers.CreationResult, error) {
	runner, nodeID, storageRoot, err := p.runner(ctx, r, false)
	if err != nil {
		return computers.CreationResult{}, err
	}
	id := remoteAgentExternalID(nodeID, r.ID)
	if r.ExternalID != "" && r.ExternalID != id {
		return computers.CreationResult{}, errors.New("reconnected to a different runtime node")
	}
	root, err := computerRoot(ctx, runner, storageRoot, r.ID)
	if err != nil {
		return computers.CreationResult{}, err
	}
	return computers.CreationResult{ExternalID: id, RootPath: root}, nil
}
