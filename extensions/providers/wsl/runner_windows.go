//go:build windows

package wsl

import (
	"context"
	"os/exec"
)

type powershellRunner struct{}

func platformRunner() Runner { return powershellRunner{} }

func (powershellRunner) Run(ctx context.Context) ([]byte, error) {
	const script = `$ErrorActionPreference = 'Stop'
$running = @{}
& wsl.exe --list --running --quiet 2>$null | ForEach-Object {
  $name = ([string]$_).Replace([char]0, '').Trim()
  if ($name) { $running[$name] = $true }
}
$items = @(Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction SilentlyContinue | ForEach-Object {
  $p = Get-ItemProperty $_.PSPath
  [pscustomobject]@{
    guid = $_.PSChildName
    name = [string]$p.DistributionName
    version = [int]$p.Version
    default_uid = [uint32]$p.DefaultUid
    running = [bool]$running[[string]$p.DistributionName]
  }
})
ConvertTo-Json -Compress -Depth 4 -InputObject @($items)`
	return exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script).Output()
}
