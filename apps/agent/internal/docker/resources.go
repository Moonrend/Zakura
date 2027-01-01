package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
)

func ValidateResources(r protocol.Resources) error {
	if err := r.Validate(false); err != nil {
		return err
	}
	if raw := strings.TrimSpace(os.Getenv("ZAKURA_CONTAINER_CPUS")); raw != "" {
		max, err := strconv.ParseFloat(raw, 64)
		if err != nil || r.CPU == 0 || !(float64(r.CPU) <= max*1000) {
			return errors.New("处理器配额超过节点上限")
		}
	}
	if raw := strings.ToLower(strings.TrimSpace(os.Getenv("ZAKURA_CONTAINER_MEMORY"))); raw != "" {
		raw = strings.TrimSuffix(raw, "b")
		scale := float64(1)
		for suffix, unit := range map[string]float64{"k": 1 << 10, "m": 1 << 20, "g": 1 << 30, "t": 1 << 40} {
			if strings.HasSuffix(raw, suffix) {
				raw = strings.TrimSuffix(raw, suffix)
				scale = unit
				break
			}
		}
		max, err := strconv.ParseFloat(raw, 64)
		if err != nil || r.Memory == 0 || !(float64(r.Memory<<20) <= max*scale) {
			return errors.New("内存配额超过节点上限")
		}
	}
	return nil
}

func CheckResourceCapacity(ctx context.Context, r protocol.Resources) error {
	if err := ValidateResources(r); err != nil {
		return err
	}
	if r.CPU == 0 {
		return nil
	}
	out, err := CommandContext(ctx, "info", "--format", "{{.NCPU}}").Output()
	n, parseErr := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || parseErr != nil || n < 1 {
		return errors.New("无法读取 Docker 处理器容量")
	}
	if r.CPU > n*1000 {
		return fmt.Errorf("当前 Docker 节点最多可用 %d 核", n)
	}
	return nil
}

func resourceArgs(r *protocol.Resources) []string {
	if r == nil {
		return []string{"--memory", containerLimitEnv("ZAKURA_CONTAINER_MEMORY", defaultContainerMemory), "--cpus", containerLimitEnv("ZAKURA_CONTAINER_CPUS", defaultContainerCPUs)}
	}
	var args []string
	if r.CPU > 0 {
		args = append(args, "--cpus", strconv.FormatFloat(float64(r.CPU)/1000, 'f', -1, 64))
	}
	if r.Memory > 0 {
		args = append(args, "--memory", fmt.Sprintf("%dm", r.Memory), "--memory-swap", fmt.Sprintf("%dm", r.Memory*2))
	}
	return args
}

// Docker update treats zero as "leave unchanged". Use the engine's capacity
// for a live reset, so the writable layer and running processes survive.
func UpdateResources(ctx context.Context, id string, r protocol.Resources) error {
	if !ValidateArgToken(id) {
		return errors.New("invalid container identity")
	}
	if err := ValidateResources(r); err != nil {
		return err
	}
	if r.CPU == 0 || r.Memory == 0 {
		out, err := CommandContext(ctx, "info", "--format", "{{.NCPU}} {{.MemTotal}}").Output()
		var cpus int
		var memory int64
		if _, scan := fmt.Sscan(string(out), &cpus, &memory); err != nil || scan != nil || cpus < 1 || memory <= 0 {
			return errors.New("无法读取 Docker 节点容量")
		}
		if r.CPU == 0 {
			r.CPU = cpus * 1000
		}
		if r.Memory == 0 {
			r.Memory = int((memory + (1 << 20) - 1) >> 20)
		}
	}
	args := append([]string{"update"}, resourceArgs(&r)...)
	if out, err := CommandContext(ctx, append(args, id)...).CombinedOutput(); err != nil {
		return fmt.Errorf("docker update: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
