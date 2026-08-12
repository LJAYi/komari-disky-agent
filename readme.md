# Komari Disky Agent

Komari Disky Agent is a Komari-compatible agent with an optional extension
provider runtime. It keeps the official Agent's host monitoring, v2 transport,
POST fallback, ping, remote task, terminal, and self-update behavior, while
adding a separate path for resource snapshots consumed by
`komari-disky-plugin`.

This project is based on
[komari-monitor/komari-agent](https://github.com/komari-monitor/komari-agent).
The upstream project and this fork are distributed under the MIT License; see
[LICENSE](LICENSE).

## Design boundary

- Standard host metrics continue through Komari's native Agent protocol.
- Extension providers describe nearby resources such as PVE, Docker, WSL, or
  Slurm without changing the standard report payload.
- Snapshots are sent only when a plugin endpoint is explicitly configured.
- A snapshot never declares its own Client UUID. The plugin must derive the
  source Client from the authenticated Agent token.

The extension runtime currently includes opt-in hardware, Docker, Proxmox, Windows WSL,
and Slurm Providers.

## Basic usage

Existing Komari Agent arguments remain compatible:

```bash
./komari-disky-agent --endpoint "https://example.com" --token "your-token"
```

Configure the optional snapshot endpoint:

```bash
./komari-disky-agent \
  --endpoint "https://example.com" \
  --token "your-token" \
  --snapshot-url "https://example.com/api/disky/v1/snapshots"
```

The same values can be supplied in the JSON config:

```json
{
  "endpoint": "https://example.com",
  "token": "your-token",
  "snapshot_url": "https://example.com/api/disky/v1/snapshots",
  "snapshot_interval": 30,
  "snapshot_timeout": 10,
  "snapshot_max_retries": 2
}
```

Snapshot transport is dormant when `snapshot_url` is empty. It can also be
disabled with `--disable-extensions` or `DISKY_DISABLE_EXTENSIONS=true`.

Run `komari-disky-agent capabilities` to inspect the standard Agent and
enabled provider capabilities.

Run `komari-disky-agent version` (or the conventional `-version`/`--version`
alias) to inspect the embedded release version, source commit, and deterministic
build time before or after deployment.

## Docker Provider

Docker discovery is disabled by default. Enable it together with the Plugin
snapshot endpoint:

```bash
./komari-disky-agent \
  --endpoint "https://example.com" \
  --token "your-token" \
  --snapshot-url "https://example.com/api/disky/v1/snapshots" \
  --docker
```

The default endpoint is `unix:///var/run/docker.sock`. The Provider reports
Docker Engine, containers, Compose projects/services, Swarm
nodes/services/tasks, images, volumes, networks, and Docker storage usage as
full resource snapshots. Running containers include best-effort CPU, memory,
network, block-I/O, PID, health, port, network, and mount details. A failed
inspect or stats request affects only that container and never invalidates the
whole snapshot. It does not collect host CPU, memory, disk, or network metrics;
the standard Agent remains authoritative for those values.

All containers are included by default except those labeled
`komari.disky.monitor=false`. Use `--docker-require-label` to require
`komari.disky.monitor=true`. Stopped containers require
`--docker-include-stopped`.

Arbitrary Docker labels are not uploaded because they may contain private
configuration. Compose/Swarm identity labels are retained. To export a custom
label, use `komari.disky.label.<name>=<value>`; the snapshot exposes it as
`<name>`.

Container environment variables are never collected. Mount inventory includes
host source paths for bind mounts and Docker-managed mountpoints for named
volumes, because those paths are needed for storage diagnosis. Treat Plugin
snapshot access as administrative data and avoid exposing its authenticated
resource endpoints publicly.

For a remote Engine, prefer an authenticated `https://` endpoint with
`--docker-tls-ca`, `--docker-tls-cert`, and `--docker-tls-key`. Plain `http://`
or `tcp://` endpoints are rejected unless `--docker-allow-http` is explicitly
set.

## Hardware Provider

Enable the read-only Linux hardware collector with `--hardware` or
`"hardware_enabled": true`. It reads hwmon plus the Linux RAPL, EDAC, CPU
frequency/thermal-throttle, PCIe AER, and watchdog sysfs interfaces. It never
writes PWM or any other control file. Temperature, fan, pump, power, voltage,
current, energy, PWM, humidity, alarm, fault, and chassis-intrusion fields are
normalized into `hardware.sensor`; reliability state is emitted as
`hardware.reliability`. `hardware.host` provides the representative system
temperature and warning/critical alert totals.

Sensor identity is derived from the resolved device path, chip/driver, kind,
and label rather than the unstable `hwmonN` number. GPU, NVMe, and drivetemp
chips are excluded so GPU and disk temperatures keep their authoritative
NVIDIA and SMART providers. Invalid zero, absolute-zero, and implausibly large
temperature readings are discarded. When Hardware and Proxmox are enabled in
the same Agent, the hardware host is automatically bound to the local
`proxmox.node` resource for Plugin-side integration.

## Proxmox Provider

Run the Agent on the PVE host and provide a read-only API token:

```bash
./komari-disky-agent ... --proxmox \
  --proxmox-token-id 'monitor@pve!disky' \
  --proxmox-token-secret 'secret' \
  --proxmox-tls-insecure
```

The Provider discovers PVE nodes, QEMU guests, LXC guests, storage definitions,
physical disks with best-effort SMART data, ZFS pools, network interfaces
(including bridges, bonds, ports, addresses, and VLAN awareness), host
relationships, and QEMU OS details when QGA responds. The normal Agent report remains the
authoritative source for the PVE host itself. Inventory endpoints are optional:
missing PVE permissions or an unsupported endpoint omits only that inventory
class and does not invalidate the node and guest snapshot. A read-only token
may need `Sys.Audit` in addition to the permissions already used for guest
discovery.

For running QEMU guests, the Provider automatically uses QGA `get-fsinfo` when
available. This supplies guest-visible filesystem totals, used bytes, and the
mountpoint array. When QGA is unavailable, QEMU disk usage is reported as
unknown instead of combining allocated virtual-disk capacity with a misleading
zero. The last valid QGA filesystem sample is retained for 60 seconds across a
transient failure.

Enable `--proxmox-qga-memory` (or `"proxmox_qga_memory": true`) to replace the
PVE/QEMU process-memory view with guest memory. The command is fixed by the
Agent: `/bin/cat /proc/meminfo` on Linux and a read-only
`Win32_OperatingSystem` query on Windows. This requires
`VM.GuestAgent.Unrestricted` only on the selected VM paths for both the backing
user and its API token. The last valid guest-memory sample is retained for 60
seconds; without a valid sample, the Agent leaves memory unknown rather than
falling back to an incompatible PVE value.

## Windows WSL Provider

Enable `--wsl` on the Windows Agent. Discovery reads the current user's WSL
registry and running-distribution list. Stable resource identity uses the WSL
registration GUID, and discovery never starts a stopped distribution. The
Windows service must run as the user who owns the WSL registrations.

## Slurm Provider

Enable `--slurm` on a Linux Agent with access to `sinfo`, `squeue`, and
`scontrol`. It reports clusters, partitions, jobs, service state, and aggregate
GPU allocation. Host and GPU device metrics continue through the normal Agent
protocol.

## Site collector mode

A Disky Agent installed on a PVE host can collect the site without installing
another Agent in every guest. Proxmox discovery stays local, while the focused
SSH Providers only discover WSL distributions or Slurm resources on selected
guests:

```text
PVE host / komari-disky-agent
├── local Proxmox API → nodes, QEMU guests, and LXC guests
├── Windows SSH → WSL registry and running state
└── Linux SSH → Slurm partitions, jobs, and GPU allocation
```

These SSH Providers do not collect generic remote host CPU, memory, disk,
network, or GPU device metrics. Agentless guests keep the PVE view; a guest may
run its own Agent only when operating-system-level host metrics are needed.

Example PVE plus remote WSL configuration:

```json
{
  "proxmox_enabled": true,
  "proxmox_instance": "site-a",
  "wsl_ssh_enabled": true,
  "wsl_ssh_instance": "windows-guest",
  "wsl_ssh_address": "192.0.2.17:22",
  "wsl_ssh_user": "windows-user",
  "wsl_ssh_private_key_path": "/etc/komari-disky-agent/keys/windows",
  "wsl_ssh_host_key": "SHA256:replace-with-pinned-fingerprint",
  "wsl_ssh_names": {"Ubuntu": "linux-workspace"},
  "wsl_ssh_parent_provider": "proxmox",
  "wsl_ssh_parent_instance": "site-a",
  "wsl_ssh_parent_resource_id": "proxmox.qemu:42"
}
```

The SSH user must be the Windows user that owns the WSL registrations. The
Provider only reads that user's registry and `wsl.exe --list --running`; it
never invokes or starts a distribution.

Set `"wsl_ssh_collect_metrics": true` (or `--wsl-ssh-metrics`) when the site
dashboard should show CPU, memory, root-disk, network, and uptime for running
WSL distributions. This opt-in mode enters only distributions returned by
`wsl.exe --list --running`; stopped distributions remain discovery-only. A
distribution that exits in the narrow interval between the running-state check
and the probe can be started by WSL, which is why metrics are disabled by
default. Local Windows Agents can use `wsl_collect_metrics` / `--wsl-metrics`.

Example PVE plus remote Slurm configuration:

```json
{
  "proxmox_enabled": true,
  "proxmox_instance": "site-b",
  "slurm_ssh_enabled": true,
  "slurm_ssh_instance": "compute-guest",
  "slurm_ssh_address": "192.0.2.25:22",
  "slurm_ssh_user": "slurm-reader",
  "slurm_ssh_private_key_path": "/etc/komari-disky-agent/keys/slurm",
  "slurm_ssh_host_key": "SHA256:replace-with-pinned-fingerprint",
  "slurm_ssh_parent_provider": "proxmox",
  "slurm_ssh_parent_instance": "site-b",
  "slurm_ssh_parent_resource_id": "proxmox.qemu:43"
}
```

Remote Slurm execution is restricted to the exact `sinfo`, `squeue`,
`scontrol`, and Slurm service-state commands used by the Provider. SSH host-key
pinning is required by default; the insecure override is intended only for
temporary diagnostics.

Keep passwords and private-key passphrases out of command-line arguments. Put
them in a root-readable JSON configuration file or protected environment
variables (`DISKY_WSL_SSH_PASSWORD`, `DISKY_WSL_SSH_KEY_PASSPHRASE`,
`DISKY_SLURM_SSH_PASSWORD`, and `DISKY_SLURM_SSH_KEY_PASSPHRASE`). Prefer
dedicated read-only SSH keys whenever possible.

## Configuration compatibility

The upstream `AGENT_*` environment variables and JSON fields are retained.
Extension-specific settings use `DISKY_*` variables:

| JSON field | Environment variable | Command flag |
| --- | --- | --- |
| `disable_extensions` | `DISKY_DISABLE_EXTENSIONS` | `--disable-extensions` |
| `snapshot_url` | `DISKY_SNAPSHOT_URL` | `--snapshot-url` |
| `snapshot_interval` | `DISKY_SNAPSHOT_INTERVAL` | `--snapshot-interval` |
| `snapshot_timeout` | `DISKY_SNAPSHOT_TIMEOUT` | `--snapshot-timeout` |
| `snapshot_max_retries` | `DISKY_SNAPSHOT_MAX_RETRIES` | `--snapshot-max-retries` |

Docker settings follow the same naming pattern, for example
`docker_endpoint` / `DISKY_DOCKER_ENDPOINT` / `--docker-endpoint`. Run
`komari-disky-agent --help` for the complete list.

Snapshot schema v1 is sent as plain JSON. Compression can be introduced by a
later schema version after both Agent and Plugin negotiate it explicitly.

See [MIGRATION.md](MIGRATION.md) before replacing an existing official Agent.

## Upstream maintenance

The Go module path is intentionally kept as
`github.com/komari-monitor/komari-agent` to minimize divergence and make
upstream synchronization auditable. Product binaries, services, release
assets, and update checks use the `komari-disky-agent` name.
