//go:build !windows

package wsl

func platformRunner(bool) Runner { return nil }
