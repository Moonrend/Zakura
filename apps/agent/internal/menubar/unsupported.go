//go:build !darwin

package menubar

import "context"

func New(string, string) (*Menu, error)         { return nil, nil }
func (*Menu) show(context.Context) func() error { return nil }
func Reopen() bool                              { return false }
