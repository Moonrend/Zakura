package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"github.com/Moonrend/Zakura/apps/agent/internal/workspacestate"
)

const healthSocket = "live.sock"

// Compose runs -healthcheck in a separate process. Ask the running agent for
// liveness so a stopped process or a previous boot can never look connected.
type connectionHealth struct {
	last atomic.Pointer[time.Time]
}

func (h *connectionHealth) heartbeat(connected bool) {
	if !connected {
		h.last.Store(nil)
		return
	}
	now := time.Now()
	h.last.Store(&now)
}

func (h *connectionHealth) live() bool {
	last := h.last.Load()
	if last == nil {
		return false
	}
	age := time.Since(*last)
	return age >= 0 && age <= 45*time.Second
}

func startHealth(state string) (func(bool), func(), error) {
	root, err := statefs.OpenRoot(state)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	directory, err := statefs.MakeChild(root, ".health", 0700)
	if err != nil {
		return nil, nil, err
	}
	defer directory.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	unlock, err := statefs.Lock(ctx, directory)
	if err != nil {
		return nil, nil, err
	}
	// A crash can leave the socket inode behind. Only the lock owner may
	// replace it. Leave regular files, legacy health data and links alone.
	if entry, err := directory.Lstat(healthSocket); err == nil && entry.Mode()&os.ModeSocket != 0 {
		if err := directory.Remove(healthSocket); err != nil {
			unlock()
			return nil, nil, err
		}
	}
	listener, err := net.Listen("unix", filepath.Join(directory.Name(), healthSocket))
	if err != nil {
		unlock()
		return nil, nil, err
	}
	var health connectionHealth
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			if health.live() {
				_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
				_, _ = conn.Write([]byte{1})
			}
			_ = conn.Close()
		}
	}()
	return health.heartbeat, func() {
		_ = listener.Close()
		<-done
		unlock()
	}, nil
}

func checkConnection(ctx context.Context, state string) error {
	root, err := statefs.OpenRoot(state)
	if err != nil {
		return err
	}
	defer root.Close()
	directory, err := statefs.Child(root, ".health")
	if err != nil {
		return err
	}
	defer directory.Close()
	entry, err := directory.Lstat(healthSocket)
	if err != nil || entry.Mode()&os.ModeSocket == 0 {
		return errors.New("node health socket unavailable")
	}
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "unix", filepath.Join(directory.Name(), healthSocket))
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var response [1]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil || response[0] != 1 {
		return errors.New("control plane connection is unavailable")
	}
	return nil
}

func checkHealth(state, data, volume string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := checkConnection(ctx, state); err != nil {
		return err
	}
	if volume == "" {
		return errors.New("workspace volume is not configured")
	}
	if err := docker.VerifyWorkspaceVolume(ctx, volume, data); err != nil {
		return err
	}
	_, err := (workspacestate.Store{StateRoot: state, DataRoot: data, VolumeName: volume}).Identity(ctx)
	return err
}
