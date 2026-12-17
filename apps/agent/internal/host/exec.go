package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	defaultJobMaxOutputBytes = 4 << 20 // 4 MiB combined stdout/stderr cap for background jobs
	maxRetainedCompletedJobs = 256
	completedJobTTL          = 15 * time.Minute
)

type ExecParams struct {
	Command        []string          `json:"command"`
	WorkingDir     string            `json:"workingDir"`
	Env            map[string]string `json:"env"`
	TimeoutMs      int               `json:"timeoutMs"`
	Stdin          string            `json:"stdin"`
	MaxOutputBytes int               `json:"maxOutputBytes,omitempty"`
}

type ExecResult struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

type outputBudget struct {
	mu        sync.Mutex
	remaining int
	limited   bool
}

type boundedOutput struct {
	budget *outputBudget
	dst    *bytes.Buffer
}

func (w *boundedOutput) Write(p []byte) (int, error) {
	w.budget.mu.Lock()
	defer w.budget.mu.Unlock()
	n := len(p)
	if w.budget.limited {
		n = min(n, w.budget.remaining)
		w.budget.remaining -= n
	}
	_, _ = w.dst.Write(p[:n])
	return len(p), nil
}

func Run(root string, p ExecParams) (ExecResult, error) {
	return RunContext(context.Background(), root, p)
}

func RunContext(ctx context.Context, root string, p ExecParams) (ExecResult, error) {
	if p.MaxOutputBytes < 0 || p.MaxOutputBytes > 16<<20 {
		return ExecResult{}, os.ErrInvalid
	}
	if p.TimeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(p.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	cmd, err := buildCmd(ctx, root, p)
	if err != nil {
		return ExecResult{}, err
	}
	var outB, errB bytes.Buffer
	budget := &outputBudget{remaining: p.MaxOutputBytes, limited: p.MaxOutputBytes > 0}
	cmd.Stdout = &boundedOutput{budget: budget, dst: &outB}
	cmd.Stderr = &boundedOutput{budget: budget, dst: &errB}
	if p.Stdin != "" {
		cmd.Stdin = bytes.NewBufferString(p.Stdin)
	}
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			return ExecResult{Stdout: outB.String(), Stderr: errB.String(), ExitCode: 1}, runErr
		}
	}
	return ExecResult{ExitCode: code, Stdout: outB.String(), Stderr: errB.String()}, nil
}

func isSensitiveAgentEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "ZAKURA_AGENT_TOKEN" || upper == "ZAKURA_SECRET" || upper == "ZAKURA_SESSION_SECRET" {
		return true
	}
	return strings.HasPrefix(upper, "ZAKURA_") && (strings.HasSuffix(upper, "_SECRET") || strings.HasSuffix(upper, "_TOKEN"))
}

func filteredBaseEnv() []string {
	raw := os.Environ()
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		k, _, _ := strings.Cut(entry, "=")
		if isSensitiveAgentEnvKey(k) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func buildCmd(ctx context.Context, root string, p ExecParams) (*exec.Cmd, error) {
	if len(p.Command) == 0 {
		return nil, os.ErrInvalid
	}
	for k, v := range p.Env {
		if k == "" || strings.ContainsAny(k, "=\x00\r\n") || strings.ContainsRune(v, '\x00') {
			return nil, fmt.Errorf("invalid environment variable")
		}
	}
	wd := root
	if p.WorkingDir != "" {
		j, err := Jail(root, p.WorkingDir)
		if err != nil {
			return nil, err
		}
		wd = j
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = windowsCmd(ctx, p.Command)
	} else {
		cmd = exec.CommandContext(ctx, p.Command[0], p.Command[1:]...)
	}
	cmd.Dir = wd
	cmd.Env = filteredBaseEnv()
	for k, v := range p.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return cmd, nil
}

func windowsCmd(ctx context.Context, command []string) *exec.Cmd {
	// 单条命令且看起来像 shell 片段时走 PowerShell；否则直接 exec。
	if len(command) == 1 {
		return exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command[0])
	}
	if command[0] == "cmd" || command[0] == "cmd.exe" {
		return exec.CommandContext(ctx, command[0], command[1:]...)
	}
	if command[0] == "powershell" || command[0] == "powershell.exe" || command[0] == "pwsh" {
		return exec.CommandContext(ctx, command[0], command[1:]...)
	}
	return exec.CommandContext(ctx, command[0], command[1:]...)
}

// Job 后台 exec，供终端轮询。
type Job struct {
	ID              string
	mu              sync.Mutex
	stdout          bytes.Buffer
	stderr          bytes.Buffer
	remainingOutput int
	exitCode        *int
	finishedAt      time.Time
	cmd             *exec.Cmd
	cancel          context.CancelFunc
}

type jobOutputWriter struct {
	job *Job
	dst *bytes.Buffer
}

func (w *jobOutputWriter) Write(p []byte) (int, error) {
	w.job.mu.Lock()
	defer w.job.mu.Unlock()
	n := min(len(p), w.job.remainingOutput)
	if n > 0 {
		_, _ = w.dst.Write(p[:n])
		w.job.remainingOutput -= n
	}
	return len(p), nil
}

type JobSnap struct {
	ID       string `json:"id"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode *int   `json:"exitCode"`
	Running  bool   `json:"running"`
}

type Registry struct {
	mu   sync.Mutex
	jobs map[string]*Job
}

func NewRegistry() *Registry {
	return &Registry{jobs: map[string]*Job{}}
}

func (r *Registry) evictCompletedLocked(now time.Time) {
	type doneEntry struct {
		id         string
		finishedAt time.Time
	}
	var done []doneEntry
	for id, j := range r.jobs {
		j.mu.Lock()
		fin := j.finishedAt
		isDone := j.exitCode != nil
		j.mu.Unlock()
		if !isDone {
			continue
		}
		if !fin.IsZero() && now.Sub(fin) > completedJobTTL {
			delete(r.jobs, id)
			continue
		}
		done = append(done, doneEntry{id: id, finishedAt: fin})
	}
	for len(done) > maxRetainedCompletedJobs {
		oldestIdx := 0
		for i := 1; i < len(done); i++ {
			if done[i].finishedAt.Before(done[oldestIdx].finishedAt) {
				oldestIdx = i
			}
		}
		delete(r.jobs, done[oldestIdx].id)
		done[oldestIdx] = done[len(done)-1]
		done = done[:len(done)-1]
	}
}

func (r *Registry) Start(root string, p ExecParams) (*JobSnap, error) {
	if p.MaxOutputBytes < 0 || p.MaxOutputBytes > 16<<20 {
		return nil, os.ErrInvalid
	}
	limit := p.MaxOutputBytes
	if limit == 0 {
		limit = defaultJobMaxOutputBytes
	}
	ctx, cancel := context.WithCancel(context.Background())
	if p.TimeoutMs > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(p.TimeoutMs)*time.Millisecond)
	}
	cmd, err := buildCmd(ctx, root, p)
	if err != nil {
		cancel()
		return nil, err
	}
	j := &Job{ID: newID(), cmd: cmd, cancel: cancel, remainingOutput: limit}
	cmd.Stdout = &jobOutputWriter{job: j, dst: &j.stdout}
	cmd.Stderr = &jobOutputWriter{job: j, dst: &j.stderr}
	if p.Stdin != "" {
		cmd.Stdin = bytes.NewBufferString(p.Stdin)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	r.mu.Lock()
	r.evictCompletedLocked(time.Now())
	r.jobs[j.ID] = j
	r.mu.Unlock()
	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		j.mu.Lock()
		j.exitCode = &code
		j.finishedAt = time.Now()
		j.mu.Unlock()
		cancel()
	}()
	return j.Snapshot(), nil
}

func (r *Registry) Get(id string) *JobSnap {
	r.mu.Lock()
	j := r.jobs[id]
	r.mu.Unlock()
	if j == nil {
		return nil
	}
	return j.Snapshot()
}

func (r *Registry) Kill(id string) *JobSnap {
	r.mu.Lock()
	j := r.jobs[id]
	r.mu.Unlock()
	if j == nil {
		return nil
	}
	j.cancel()
	if j.cmd.Process != nil {
		_ = j.cmd.Process.Kill()
	}
	return j.Snapshot()
}

func (j *Job) Snapshot() *JobSnap {
	j.mu.Lock()
	defer j.mu.Unlock()
	return &JobSnap{
		ID:       j.ID,
		Stdout:   j.stdout.String(),
		Stderr:   j.stderr.String(),
		ExitCode: j.exitCode,
		Running:  j.exitCode == nil,
	}
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
