//go:build !darwin

package desktop

import "context"

func Access() (bool, bool)                          { return false, false }
func permissions(bool) string                       { return "unsupported" }
func perform(context.Context, request) (any, error) { return nil, ErrDenied }
