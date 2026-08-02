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
