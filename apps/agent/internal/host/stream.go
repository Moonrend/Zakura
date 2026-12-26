package host

import (
	"context"
	"io"
	"os/exec"
	"sync"
)

// LiveStream 统一的交互流（PTY / ConPTY / docker exec -i）。
type LiveStream struct {
	closeOnce sync.Once
	ID        string
	Mode      string
	In        io.WriteCloser
	Out       io.ReadCloser
	Cmd       *exec.Cmd
	Cancel    func()
	ResizeFn  func(cols, rows int) error
	WaitFn    func() int
}

func (s *LiveStream) Wait() int {
	if s.WaitFn != nil {
		return s.WaitFn()
	}
	if s.Cmd != nil {
		_ = s.Cmd.Wait()
		if s.Cmd.ProcessState != nil {
			return s.Cmd.ProcessState.ExitCode()
		}
	}
	return -1
}

func (s *LiveStream) Write(b []byte) (int, error) { return s.In.Write(b) }

// WriteContext aborts the exact transport when its peer stops draining stdin.
// A partial protocol frame must never be retried on this or a replacement stream.
func (s *LiveStream) WriteContext(ctx context.Context, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	n, err := s.Write(b)
	if !stop() {
		return ctx.Err()
	}
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}
func (s *LiveStream) Read(b []byte) (int, error) { return s.Out.Read(b) }
func (s *LiveStream) Resize(cols, rows int) error {
	if s.ResizeFn != nil {
		return s.ResizeFn(cols, rows)
	}
	return nil
}
func (s *LiveStream) Close() error {
	s.closeOnce.Do(func() {
		if s.Cancel != nil {
			s.Cancel()
		}
		if s.Cmd != nil && s.Cmd.Process != nil {
			_ = s.Cmd.Process.Kill()
		}
		_ = s.In.Close()
		_ = s.Out.Close()
	})
	return nil
}

func newPipeSession(id string, stdin io.WriteCloser, stdout io.ReadCloser, cmd *exec.Cmd, cancel func()) *LiveStream {
	return &LiveStream{ID: id, Mode: "pipe", In: stdin, Out: stdout, Cmd: cmd, Cancel: cancel}
}
