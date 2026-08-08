# Migrating from Komari Agent

Komari Disky Agent is intended to replace, not run alongside, the official
Agent for the same Komari Client token. Two processes reporting with one token
can overwrite latest status and compete for the v2 connection.

## Safe migration

1. Record the existing endpoint, token, flags, and service configuration.
2. Stop and disable the `komari-agent` service.
3. Install `komari-disky-agent` and reuse the same standard Agent settings.
4. Start without a snapshot URL and verify normal host metrics, tasks, and
   connectivity.
5. Configure `snapshot_url` only after `komari-disky-plugin` is installed.
6. Remove the old service after the replacement has remained healthy.

The service and binary names are different, so the old installation is not
silently overwritten. Existing `AGENT_*` environment variables remain valid.

## Rollback

Stop and disable `komari-disky-agent`, then re-enable the original
`komari-agent` service with the saved configuration. Never leave both enabled
with the same token.

## Release deployment helper

For a first production installation on a Linux systemd host, keep all secrets
in an absolute-path JSON config and use the transactional installer. It installs
and enables the hardened service, verifies the release checksum and embedded
version, and restores the prior unit and binary if startup validation fails:

```bash
sudo scripts/install-systemd.sh Snapshot-YYMMDDHHMM \
  --config /opt/komari-disky-agent/config.json
```

The installed unit uses `Restart=always`, waits for `network-online.target`, and
is enabled for reboot persistence. The config is restricted to mode `0600`.

For an existing Disky Agent service, `scripts/deploy-release.sh` downloads a
named GitHub Release, verifies `SHA256SUMS`, checks the embedded build identity,
validates the configured Providers, and atomically replaces the binary. If the
service does not become active, it restores the previous binary automatically.

```bash
sudo scripts/deploy-release.sh Snapshot-YYMMDDHHMM \
  --config /opt/komari-disky-agent/config.json
```

The command prints the explicit rollback path. Use only that path when rolling
back; the rollback helper never guesses which backup should be restored:

```bash
sudo scripts/rollback-release.sh \
  --backup /opt/komari-disky-agent/komari-disky-agent.rollback-YYYYMMDDTHHMMSSZ
```
