// SPDX-License-Identifier: AGPL-3.0-or-later
package host

import (
	"encoding/base64"
	"errors"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func ReadManaged(root, rel string) (map[string]any, error) {
	r, _, err := rootedPath(root, rel, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return (PinnedFS{Root: r, HostPath: root}).ReadManaged(rel)
}

// Read a single regular file without a network round trip per path component.
// The caller still authenticates the content against the server-side manifest.
func (fs PinnedFS) ReadManaged(rel string) (map[string]any, error) {
	name, err := fs.resolve(rel)
	if err != nil {
		return nil, err
	}
	const limit = 2 << 20
	invalid := errors.New("unsafe or modified managed file")
	parts := strings.Split(name, string(filepath.Separator))
	inspect := func() (os.FileInfo, error) {
		var current string
		for i, part := range parts {
			current = filepath.Join(current, part)
			st, err := fs.Root.Lstat(current)
			if err != nil {
				return nil, err
			}
			if i == len(parts)-1 {
				if !st.Mode().IsRegular() || st.Size() > limit {
					return nil, invalid
				}
				return st, nil
			}
			if !st.IsDir() {
				return nil, invalid
			}
		}
		return nil, invalid
	}
	before, err := inspect()
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"exists": false}, nil
	}
	if err != nil {
		return nil, invalid
	}
	// Resolve each parent through a pinned handle. A replaced path cannot
	// redirect a later open after the no-follow checks above.
	parent := fs.Root
	for _, part := range parts[:len(parts)-1] {
		child, childErr := statefs.Child(parent, part)
		if parent != fs.Root {
			_ = parent.Close()
		}
		if childErr != nil {
			return nil, invalid
		}
		parent = child
	}
	if parent != fs.Root {
		defer parent.Close()
	}
	f, err := parent.OpenFile(parts[len(parts)-1], managedOpenFlags, 0)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	same := func(st os.FileInfo) bool {
		return st != nil && os.SameFile(before, st) && st.Mode() == before.Mode() && st.Size() == before.Size() && st.ModTime().Equal(before.ModTime())
	}
	if st, err := f.Stat(); err != nil || !same(st) {
		return nil, invalid
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != before.Size() {
		return nil, invalid
	}
	if after, err := inspect(); err != nil || !same(after) {
		return nil, invalid
	}
	return map[string]any{"exists": true, "base64": base64.StdEncoding.EncodeToString(data), "mode": before.Mode().String()}, nil
}
