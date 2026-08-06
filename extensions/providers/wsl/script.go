package wsl

// DiscoveryPowerShellScript only reads the current Windows user's WSL
// registrations and running state. It never invokes a distribution.
const DiscoveryPowerShellScript = `$running = @{}
try {
  & wsl.exe --list --running --quiet 2>$null | ForEach-Object {
    $name = ([string]$_).Replace([char]0, '').Trim()
    if ($name) { $running[$name] = $true }
  }
} catch {}
$items = @()
try {
  $items = @(Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction Stop | ForEach-Object {
    try {
      $p = Get-ItemProperty $_.PSPath -ErrorAction Stop
      [pscustomobject]@{
        guid = $_.PSChildName
        name = [string]$p.DistributionName
        version = [int]$p.Version
        default_uid = [uint32]$p.DefaultUid
        running = ([bool]$running[[string]$p.DistributionName]) -or ([int]$p.State -eq 1)
      }
    } catch {}
  })
} catch {}
ConvertTo-Json -Compress -Depth 4 -InputObject @($items)`
