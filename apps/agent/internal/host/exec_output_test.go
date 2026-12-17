package host

import (
	"bytes"
	"sync"
	"testing"
)

func TestBoundedExecOutputCombinedBudget(t *testing.T) {
	budget := &outputBudget{remaining: 16384, limited: true}
	var out, stderr bytes.Buffer
	writers := []*boundedOutput{{budget: budget, dst: &out}, {budget: budget, dst: &stderr}}
	var wg sync.WaitGroup
	for _, writer := range writers {
		wg.Add(1)
		go func(w *boundedOutput) {
			defer wg.Done()
			payload := bytes.Repeat([]byte("x"), 10000)
			for i := 0; i < 10; i++ {
				if n, err := w.Write(payload); n != len(payload) || err != nil {
					t.Errorf("drain returned %d, %v", n, err)
				}
			}
		}(writer)
	}
	wg.Wait()
	if out.Len()+stderr.Len() != 16384 {
		t.Fatalf("combined bytes=%d", out.Len()+stderr.Len())
	}
}

func TestBoundedExecOutputDefaultCompatibility(t *testing.T) {
	var out bytes.Buffer
	writer := &boundedOutput{budget: &outputBudget{}, dst: &out}
	payload := bytes.Repeat([]byte("x"), 20000)
	_, _ = writer.Write(payload)
	if out.Len() != len(payload) {
		t.Fatal("default command output was truncated")
	}
}

func TestFilteredBaseEnvStripsAgentSecrets(t *testing.T) {
	t.Setenv("ZAKURA_AGENT_TOKEN", "rnr_secret_token")
	t.Setenv("ZAKURA_CUSTOM_SECRET", "top_secret")
	t.Setenv("ZAKURA_SAFE_VAR", "keep_me")
	env := filteredBaseEnv()
	foundSafe := false
	for _, entry := range env {
		if entry == "ZAKURA_SAFE_VAR=keep_me" {
			foundSafe = true
		}
		if entry == "ZAKURA_AGENT_TOKEN=rnr_secret_token" || entry == "ZAKURA_CUSTOM_SECRET=top_secret" {
			t.Fatalf("sensitive env leaked to child process: %s", entry)
		}
	}
	if !foundSafe {
		t.Fatal("non-sensitive env var was unexpectedly stripped")
	}
}

func TestJobOutputWriterIsBoundedAndRaceFree(t *testing.T) {
	j := &Job{ID: "job1", remainingOutput: 1024}
	wOut := &jobOutputWriter{job: j, dst: &j.stdout}
	wErr := &jobOutputWriter{job: j, dst: &j.stderr}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_, _ = wOut.Write(bytes.Repeat([]byte("a"), 50))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_, _ = wErr.Write(bytes.Repeat([]byte("b"), 50))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = j.Snapshot()
		}
	}()
	wg.Wait()
	snap := j.Snapshot()
	if len(snap.Stdout)+len(snap.Stderr) != 1024 {
		t.Fatalf("expected combined job output to cap at 1024, got %d", len(snap.Stdout)+len(snap.Stderr))
	}
}
