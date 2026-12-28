// SPDX-License-Identifier: AGPL-3.0-or-later
package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
)

// PrivateHome reserves a new leaf, never adopts an existing directory. Check
// walks the same pinned parents without creating anything, including on ENOENT.
func PrivateHome(root, rel string, create bool) (map[string]any, error) {
	r, _, err := rootedPath(root, rel, create)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return (PinnedFS{Root: r, HostPath: root}).PrivateHome(rel, create)
}

func (f PinnedFS) PrivateHome(rel string, create bool) (map[string]any, error) {
	p, err := f.resolve(rel)
	if err != nil || p == "." {
		return nil, errors.New("invalid private home")
	}
	dir := f.Root
	parts := strings.Split(p, string(filepath.Separator))
	for i, part := range parts {
		leaf := i == len(parts)-1
		if create {
			if err := dir.Mkdir(part, 0700); err != nil && (!os.IsExist(err) || leaf) {
				return nil, errors.New("cannot reserve private home")
			}
		}
		child, err := statefs.Child(dir, part)
		if err != nil {
			if !create && os.IsNotExist(err) {
				return map[string]any{"private": false}, nil
			}
			return nil, errors.New("unsafe private home")
		}
		defer child.Close()
		dir = child
	}
	info, err := dir.Stat(".")
	if err != nil {
		return nil, errors.New("cannot check private home")
	}
	return map[string]any{"private": info.IsDir() && info.Mode().Perm() == 0700, "created": create}, nil
}
