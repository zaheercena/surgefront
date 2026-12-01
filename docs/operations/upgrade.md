# Upgrades

Migrations are forward-only. `schema_migrations` stores the version, name, and SHA-256 of each applied file. `serve` does not migrate. `surgefront migrate` does, under a PostgreSQL advisory lock.

## Order

1. Read the changelog for the target version.
2. Take a PostgreSQL dump. See [backup](backup.md).
3. Deploy the new binary beside the running one. Do not point `serve` at it yet.
4. Run `surgefront migrate` with the new binary. A checksum mismatch, a renamed file, or a gap stops the migrator and leaves the previous version applied. The failed file's transaction rolls back.
5. Confirm `surgefront migrate` exits 0. Run it again. The second run applies nothing.
6. Restart `serve` on the new binary. Readiness must be 200 before traffic moves.
7. Keep the previous binary until the new process has passed a queue join and a proxied request.

A database migrated by a newer binary can refuse an older binary when the checksum or a later version does not match. Roll forward with a fix, or restore the dump and start the previous binary. There is no down migration.

## More than one process

Instances share Redis and PostgreSQL. During the restart, old and new processes may run together only when the new migration is backward compatible with the old binary. Prefer draining one instance at a time: migrate first, then restart each instance. Queue admission stays correct across instances because each grant is one Redis script. Do not run two migrators on purpose. The advisory lock makes the second one wait or fail rather than apply the same file twice.

## Configuration

New `SURGEFRONT_*` variables are optional unless the changelog says otherwise. An empty value is an error. Unset means the default. `SURGEFRONT_TOKEN_KEYS` must keep every key id that still has live cookies. Put the new signing key first when rotating, leave the old id in the list until those cookies expire, then remove it.

## What this repository does not automate

Image tags, load-balancer draining, and a scheduled restore drill are operator steps. The Compose file builds `surgefront:local` and runs `migrate` once before `serve`. It was not executed in the environment that added the metrics work, because Docker was not available there.
