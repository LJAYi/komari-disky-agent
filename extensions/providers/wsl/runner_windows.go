//go:build windows

package wsl

import (
	"context"
	"os/exec"
)

type powershellRunner struct{}

func platformRunner() Runner { return powershellRunner{} }

func (powershellRunner) Run(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", DiscoveryPowerShellScript).Output()
}
