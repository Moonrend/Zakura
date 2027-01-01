//go:build !darwin

package desktop

import "context"

func permissions(bool) string                       { return "unsupported" }
func perform(context.Context, request) (any, error) { return nil, ErrDenied }
