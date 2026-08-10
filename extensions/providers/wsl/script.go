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

// MetricsPowerShellScript first discovers the running distribution set, then
// probes only names present in that set. It is opt-in because invoking wsl.exe
// with -d enters a distribution; a distribution that exits in the narrow
// interval between the running-state check and the probe could be started.
const MetricsPowerShellScript = `$running = @{}
try {
  & wsl.exe --list --running --quiet 2>$null | ForEach-Object {
    $name = ([string]$_).Replace([char]0, '').Trim()
    if ($name) { $running[$name] = $true }
  }
} catch {}
$probe = @'
read _ u1 n1 s1 i1 w1 q1 sq1 st1 rest < /proc/stat
t1=$((u1+n1+s1+i1+w1+q1+sq1+st1)); idle1=$((i1+w1))
sleep 0.2
read _ u2 n2 s2 i2 w2 q2 sq2 st2 rest < /proc/stat
t2=$((u2+n2+s2+i2+w2+q2+sq2+st2)); idle2=$((i2+w2))
cpu=$(awk -v dt="$((t2-t1))" -v di="$((idle2-idle1))" 'BEGIN { if (dt > 0) printf "%.4f", (dt-di)*100/dt; else print "0" }')
mem_total=$(awk '/^MemTotal:/ {printf "%.0f", $2*1024}' /proc/meminfo)
mem_available=$(awk '/^MemAvailable:/ {printf "%.0f", $2*1024}' /proc/meminfo)
mem_used=$((mem_total-mem_available))
set -- $(df -Pk / | awk 'NR==2 {printf "%.0f %.0f", $3*1024, $2*1024}')
disk_used=${1:-0}; disk_total=${2:-0}
set -- $(awk 'NR>2 && $1 != "lo:" {rx+=$2; tx+=$10} END {printf "%.0f %.0f", rx, tx}' /proc/net/dev)
network_rx=${1:-0}; network_tx=${2:-0}
uptime=$(awk '{printf "%.0f", $1}' /proc/uptime)
printf '{"cpu.percent":%s,"memory.used_bytes":%s,"memory.total_bytes":%s,"disk.used_bytes":%s,"disk.total_bytes":%s,"network.rx_bytes":%s,"network.tx_bytes":%s,"uptime.seconds":%s}' "$cpu" "$mem_used" "$mem_total" "$disk_used" "$disk_total" "$network_rx" "$network_tx" "$uptime"
'@
$probeEncoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($probe))
$probeCommand = "echo $probeEncoded | base64 -d | sh"
$items = @()
try {
  $items = @(Get-ChildItem 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss' -ErrorAction Stop | ForEach-Object {
    try {
      $p = Get-ItemProperty $_.PSPath -ErrorAction Stop
      $distributionName = [string]$p.DistributionName
      $isRunning = ([bool]$running[$distributionName]) -or ([int]$p.State -eq 1)
      $metrics = $null
      $metricError = $null
      if ($isRunning) {
        try {
          # Windows PowerShell 5.1 reconstructs native command lines and can
          # corrupt the quotes/newlines in a shell program passed directly as
          # an argument. Send a base64-only command instead so sh receives one
          # stable argument through Windows OpenSSH and wsl.exe.
          $metricOutput = @(& wsl.exe -d $distributionName --exec sh -lc $probeCommand 2>$null)
          # Some Windows OpenSSH/WSL combinations return useful stdout without
          # a reliable native exit status. Treat valid JSON as authoritative.
          if ($metricOutput.Count -gt 0) {
            $metrics = ([string]::Join('', $metricOutput) | ConvertFrom-Json -ErrorAction Stop)
          } else {
            $metricError = "WSL metric probe returned no output (exit $LASTEXITCODE)"
          }
        } catch { $metricError = $_.Exception.Message }
      }
      [pscustomobject]@{
        guid = $_.PSChildName
        name = $distributionName
        version = [int]$p.Version
        default_uid = [uint32]$p.DefaultUid
        running = $isRunning
        metrics = $metrics
        metric_error = $metricError
      }
    } catch {}
  })
} catch {}
ConvertTo-Json -Compress -Depth 6 -InputObject @($items)`
