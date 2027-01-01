package workspace

import (
	"encoding/json"
	"errors"
)

// Zero means no workspace-specific limit. A missing Resources object preserves
// the node's historical defaults for existing installations.
type Resources struct {
	CPU     int `json:"cpuMillis"`
	Memory  int `json:"memoryMiB"`
	Storage int `json:"storageGiB"`
}

func (r *Resources) UnmarshalJSON(data []byte) error {
	var v struct {
		CPU     *int `json:"cpuMillis"`
		Memory  *int `json:"memoryMiB"`
		Storage *int `json:"storageGiB"`
	}
	if json.Unmarshal(data, &v) != nil || v.CPU == nil || v.Memory == nil || v.Storage == nil {
		return errors.New("all resource limits are required")
	}
	*r = Resources{*v.CPU, *v.Memory, *v.Storage}
	return r.Validate(false)
}

func (r Resources) Validate(shared bool) error {
	if r.CPU != 0 && (r.CPU < 250 || r.CPU > 64000) || r.Memory != 0 && (r.Memory < 512 || r.Memory > 262144) || r.Storage < 0 || r.Storage > 16384 {
		return errors.New("工作区资源限制超出可选范围")
	}
	if shared && (r.CPU == 0 || r.CPU > 2000 || r.Memory == 0 || r.Memory > 4096 || r.Storage == 0 || r.Storage > 50) {
		return errors.New("共享节点最多可用 2 核、4 GiB 内存和 50 GiB 数据盘，请选择有限额度")
	}
	return nil
}
