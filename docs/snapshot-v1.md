# Extension Snapshot v1

Snapshot v1 carries full, current resource state from one authenticated Agent
provider instance to Komari Disky Plugin.

## Scope and authentication

The replacement scope is:

```text
authenticated Client + provider + provider_instance
```

The Agent token is sent as the `token` query parameter. The payload has no
`source_client_uuid`; the Plugin must derive the Client UUID from Komari's
authenticated request context.

## Envelope

Required envelope fields are:

- `schema_version`: integer `1`
- `provider` and `provider_instance`: stable scope names
- `generation_id`: UUIDv4 generated when the Agent extension runtime starts
- `snapshot_id`: UUIDv4 generated once per collected snapshot and reused for retries
- `sequence`: monotonically increasing per provider scope within a generation
- `collected_at`: UTC RFC 3339 timestamp
- `ttl_seconds`: positive lifetime selected by the provider
- `mode`: always `full` in v1
- `resources` and `relationships`: required full replacement arrays, emitted as
  `[]` when empty rather than omitted or `null`

An accepted empty full snapshot clears the scope. A collection error sends no
snapshot, leaving the previous data available until its TTL expires.

The Plugin should treat repeated `snapshot_id` values as idempotent, reject an
older sequence within the same generation, and accept sequence reset when a
new `generation_id` appears.

Snapshot v1 uses uncompressed JSON. Request compression and incremental or
chunked snapshots are outside v1.
