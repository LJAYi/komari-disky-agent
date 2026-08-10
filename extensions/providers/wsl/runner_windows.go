//go:build windows

package wsl

import (
	"context"
	"os/exec"
)

type powershellRunner struct{ script string }

func platformRunner(collectMetrics bool) Runner {
	script := DiscoveryPowerShellScript
	if collectMetrics {
		script = MetricsPowerShellScript
	}
	return powershellRunner{script: script}
}

func (r powershellRunner) Run(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", r.script).Output()
}
