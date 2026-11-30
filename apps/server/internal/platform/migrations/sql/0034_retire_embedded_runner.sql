-- Retain historical identities with storage or outstanding operations. Their
-- executor is disabled. Never attach their disk receipts to another node.
CREATE TEMP TABLE retired_runner_candidates AS
SELECT n.id, n.tenant_id,
  (SELECT CASE WHEN COUNT(*)=1 THEN MIN(i.node_id) END
   FROM node_installations i JOIN runtime_nodes r ON r.id=i.node_id AND r.tenant_id=i.tenant_id AND r.incarnation=i.node_incarnation
   WHERE i.tenant_id=n.tenant_id AND i.revoked=FALSE AND r.kind='server') AS replacement
FROM runtime_nodes n WHERE n.kind='local'
AND NOT EXISTS (SELECT 1 FROM workspace_disks WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM workspace_instances WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM workspace_cleanup_tombstones WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM workspace_create_operations WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM workspace_connections WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM acp_device_auth_attempts WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM acp_profile_auth_locks WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM runtime_connection_tickets WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM managed_container_cleanup_intents WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM node_installations WHERE node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM component_instances WHERE runtime_node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM managed_containers WHERE runtime_node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM port_exposures WHERE runtime_node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM workspace_migrations WHERE source_node_id=n.id OR target_node_id=n.id)
AND NOT EXISTS (SELECT 1 FROM spaces WHERE runtime_node_id=n.id AND (tenant_id<>n.tenant_id OR workspace_kind<>'container' OR workspace_status NOT IN ('stopped','ready') OR workspace_generation<>0 OR current_workspace_instance_id IS NOT NULL))
AND NOT EXISTS (SELECT 1 FROM computers WHERE runtime_node_id=n.id AND (tenant_id<>n.tenant_id OR provider<>'server' OR legacy_workspace_kind IS NULL OR legacy_workspace_kind<>'container'));
-- statement-breakpoint
UPDATE spaces SET runtime_node_id=(SELECT replacement FROM retired_runner_candidates WHERE id=spaces.runtime_node_id)
WHERE runtime_node_id IN (SELECT id FROM retired_runner_candidates WHERE replacement IS NOT NULL);
-- statement-breakpoint
UPDATE computers SET runtime_node_id=(SELECT replacement FROM retired_runner_candidates WHERE id=computers.runtime_node_id)
WHERE runtime_node_id IN (SELECT id FROM retired_runner_candidates WHERE replacement IS NOT NULL);
-- statement-breakpoint
DELETE FROM runtime_nodes WHERE id IN (SELECT id FROM retired_runner_candidates)
AND NOT EXISTS (SELECT 1 FROM spaces WHERE runtime_node_id=runtime_nodes.id)
AND NOT EXISTS (SELECT 1 FROM computers WHERE runtime_node_id=runtime_nodes.id);
-- statement-breakpoint
UPDATE runtime_nodes SET status='offline' WHERE kind='local';
-- statement-breakpoint
DROP TABLE retired_runner_candidates;
