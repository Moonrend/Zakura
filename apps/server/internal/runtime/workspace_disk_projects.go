package runtime

import (
	"context"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"gorm.io/gorm"
)

type projectInventory struct {
	diskID  string
	present map[string]bool
}

// Directory presence is a live view of the accepted disk. Only explicit project
// mutations record associations, never a listing or a failed probe.
func (h *handler) projectDiskPresence(ctx context.Context, tenant, space string, projects []models.SpaceProject) (*projectInventory, error) {
	accepted, ok := ctx.Value(workspaceRequestTargetKey{}).(Space)
	if !ok || accepted.TenantID != tenant || accepted.ID != space {
		var err error
		accepted, err = h.store.GetSpace(ctx, tenant, space)
		if err != nil {
			return nil, err
		}
	}
	present := make(map[string]bool, len(projects))
	if accepted.CurrentWorkspaceInstanceID == nil {
		for _, project := range projects {
			present[project.Slug] = accepted.WorkspaceGeneration == 0 && project.HasWorkspace
		}
		return &projectInventory{present: present}, nil
	}
	ctx = context.WithValue(ctx, workspaceRequestTargetKey{}, accepted)
	exec, err := h.resolveServerComputer(ctx, tenant, space)
	if err != nil {
		return nil, err
	}
	remote, err := h.remotePinnedWorkspace(ctx, exec)
	if err != nil {
		return nil, err
	}
	_, entries, err := remote.list(ctx, "/projects")
	if err != nil {
		if !workspaceMissing(err) {
			return nil, err
		}
		// A missing disk or mount is not evidence that /projects is empty.
		if _, _, err := remote.list(ctx, "/"); err != nil {
			return nil, err
		}
	}
	for _, entry := range entries {
		if entry.IsDir {
			present[entry.Name] = true
		}
	}
	// Recheck the target after the RPC. Read-only callers need the same
	// generation fence as mutations, without taking a write lock on the space.
	var matches int64
	q := matchingWorkspaceInstance(h.deps.Gorm.WithContext(ctx), tenant, space, accepted.CurrentWorkspaceInstanceID, accepted.WorkspaceGeneration)
	if err := q.Count(&matches).Error; err != nil {
		return nil, err
	}
	if matches != 1 {
		return nil, workspaces.ErrTargetRevoked
	}
	return &projectInventory{diskID: exec.workspace.Target.DiskID, present: present}, nil
}

func matchingWorkspaceInstance(tx *gorm.DB, tenant, space string, instance *string, generation int64) *gorm.DB {
	q := tx.Table("spaces").Where("tenant_id=? AND id=? AND deletion_pending=FALSE AND workspace_generation=?", tenant, space, generation)
	if instance == nil {
		q = q.Where("current_workspace_instance_id IS NULL")
	} else {
		q = q.Where("current_workspace_instance_id=?", *instance)
	}
	return q
}

func lockWorkspaceInstance(tx *gorm.DB, tenant, space string, instance *string, generation int64) error {
	result := matchingWorkspaceInstance(tx, tenant, space, instance, generation).UpdateColumn("workspace_generation", generation)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return workspaces.ErrTargetRevoked
	}
	return nil
}

func (h *handler) saveProjectDiskPresence(tx *gorm.DB, tenant, space, disk, project, slug string, present bool) error {
	if !present {
		return tx.Exec("DELETE FROM workspace_disk_projects WHERE tenant_id=? AND space_id=? AND disk_id=? AND project_id=?", tenant, space, disk, project).Error
	}
	return tx.Exec(`INSERT INTO workspace_disk_projects(tenant_id,space_id,disk_id,project_id,path,verified_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(disk_id,project_id) DO UPDATE SET path=excluded.path,verified_at=excluded.verified_at
		WHERE workspace_disk_projects.tenant_id=excluded.tenant_id AND workspace_disk_projects.space_id=excluded.space_id
		AND (workspace_disk_projects.path<>excluded.path OR workspace_disk_projects.verified_at IS NULL)`,
		tenant, space, disk, project, projectRemotePath(slug), runtimeTimeString(h.store.now())).Error
}

func projectIntentMatches(in projectIntent, instance *string, generation int64) bool {
	return in.Generation == generation && (in.InstanceID == nil && instance == nil || in.InstanceID != nil && instance != nil && *in.InstanceID == *instance)
}

func projectIntentSlot(in projectIntent) string {
	if in.InstanceID == nil {
		return in.Slug
	}
	return *in.InstanceID + ":" + in.Slug
}

func projectIntentAt(ops map[string]any, in projectIntent) (string, projectIntent, error) {
	for key, value := range ops {
		other, err := decodeProjectIntent(value)
		if err != nil {
			return "", projectIntent{}, err
		}
		if other.Slug == in.Slug && projectIntentMatches(other, in.InstanceID, in.Generation) {
			return key, other, nil
		}
	}
	return "", projectIntent{}, nil
}
