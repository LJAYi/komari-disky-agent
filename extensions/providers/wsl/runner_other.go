//go:build !windows

package wsl

func platformRunner() Runner { return nil }
