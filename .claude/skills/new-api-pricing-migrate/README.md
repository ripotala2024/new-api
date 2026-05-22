# new-api-pricing-migrate — quick reference

Migrate New API's group + pricing config between PostgreSQL deployments by
operating on the `options` table directly.

## Prerequisites

- `docker` (host can `docker exec` into the target PG container)
- `jq`
- bash 4+

## White-list

Edit `scripts/keys.txt` — one key per line, lines starting with `#` ignored.

## Export

```sh
bash scripts/export.sh [--container <name>] [--db new-api] [--user postgres] [--out ./out]
```

Outputs in `<out>/`:

- `pricing-<ts>.json` — primary, human-diffable
- `pricing-<ts>.sql` — fallback, runnable via `psql -f`
- `pricing-<ts>.summary.txt` — per-key length + preview

## Import

```sh
bash scripts/import.sh <pricing-json> [--container <name>] [--db new-api] [--user postgres] [--yes]
```

Behavior:

1. Auto-creates `backup-<ts>.json` next to the input.
2. Shows `[ADD] / [UPDATE] / [UNCHANGED]` diff and asks Y/n (skip with `--yes`).
3. Applies in a single PG transaction — all-or-nothing.
4. Keys outside the white-list, even if present in the input, are skipped with a warning.
5. New API's running gateway picks up changes within ~10s (`SyncOptions` interval).

## Rollback

The auto-backup IS the rollback artifact. Re-run import on it:

```sh
bash scripts/import.sh path/to/backup-<ts>.json --yes
```

## Adding a new pricing key (when New API gains one)

1. Append the key name to `scripts/keys.txt`.
2. Re-export — the new key is included automatically.
3. Re-import — the new key is in scope.

No code change needed.

## Container detection

If `--container` is omitted, scans `docker ps` for any container whose name or
image matches `postgres` (case-insensitive). One match → auto. Multiple → prompt
to choose. Zero → error out.

## SQL fallback (no Docker on target)

Copy the `.sql` to the target host and:

```sh
psql -h <host> -U <user> -d <db> -f pricing-<ts>.sql
```

Same `INSERT ... ON CONFLICT ("key") DO UPDATE` semantics as the script, but no
auto-backup. Take a `pg_dump options` snapshot manually first if you care.
