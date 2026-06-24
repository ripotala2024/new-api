# new-api-config-migrate — quick reference

Migrate New API config between PostgreSQL deployments by operating on the
database directly. Two independent capabilities:

- **Group + pricing** (`options` table) — `export-pricing.sh` / `import-pricing.sh`
- **Channels** (`channels` + `abilities` tables) — `export-channels.sh` / `import-channels.sh`

**Recommended entry point:** `migrate.sh` — a wizard/menu front end (also runs
standalone). Its `export-all` / `import-all` bundle every section into one
**`new-api-config-<ts>.tar.gz`** archive (with a `manifest.json` index inside), so a
full move is one export and one import. The export flow can upload the archive to
OSS; the import flow can list bucket archives newest-first, download a chosen one, and
import it in one step. Each section keeps its own semantics; adding a section later
only needs its scripts plus one line in `export-all.sh`.

The interactive menu is two-level: the top level is **export-all / import-all /
single-section (advanced) / OSS / quit**; the four single-section operations
(export+import pricing, export+import channels) live under the advanced submenu.

Plus `oss-transfer.sh` (`list`/`upload`/`download`/`fetch`/`test`) to ship the
archive via Aliyun OSS.

## Prerequisites

- `docker` (host can `docker exec` into the target PG container)
- `jq`
- bash 3.2+ (works with macOS' default bash)

## Bundle (all sections at once)

```sh
# interactive menu
bash scripts/migrate.sh

# non-interactive
bash scripts/migrate.sh export-all [--container <name>] [--db new-api] [--user postgres] [--out ./out]
bash scripts/migrate.sh import-all <archive.tar.gz|bundle-dir|manifest.json> [--container <name>] [--db new-api] [--user postgres] [--yes]
```

`export-all` produces `<out>/new-api-config-<ts>.tar.gz` (intermediate files removed;
archive path printed on stdout). `import-all` accepts that tar.gz (extracted to a temp
dir), a bundle dir, or a manifest; it reads the manifest, shows the per-section plan,
and runs each section's own importer in order (pricing = per-key upsert, channels =
whole-table overwrite), each with its own auto-backup (rescued next to the archive
when importing from a tar.gz). The per-section commands below remain for single-scope use.

## White-list

Edit `scripts/keys.txt` — one key per line, lines starting with `#` ignored.

## Export

```sh
bash scripts/export-pricing.sh [--container <name>] [--db new-api] [--user postgres] [--out ./out]
```

Outputs in `<out>/`:

- `pricing-<ts>.json` — primary, human-diffable
- `pricing-<ts>.sql` — fallback, runnable via `psql -f`
- `pricing-<ts>.summary.txt` — per-key length + preview

## Import

```sh
bash scripts/import-pricing.sh <pricing-json> [--container <name>] [--db new-api] [--user postgres] [--yes]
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
bash scripts/import-pricing.sh path/to/backup-<ts>.json --yes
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

---

# Channel migration (channels + abilities)

Migrates the **channel** configuration — the `channels` table (provider, base
url, models, group, mappings, and the **plaintext upstream API key**) plus the
`abilities` table (the derived channel×model×group routing map New API uses for
dispatch). Both tables move together so the target is fully consistent without
relying on New API to rebuild anything.

> ⚠ **The export artifact contains plaintext API keys.** Guard it, and delete it
> after use. The summary file masks keys, but the JSON does not.

## Export channels

```sh
bash scripts/export-channels.sh [--container <name>] [--db new-api] [--user postgres] [--out ./out]
```

Outputs in `<out>/`:

- `channels-<ts>.json` — primary; `{exported_at, source, counts, channels[], abilities[]}`
- `channels-<ts>.summary.txt` — per-channel id/type/status/model-count/name, **key masked**

Whole-row serialization (`row_to_json`) — if New API adds channel columns later,
they are captured automatically; no script change needed.

## Import channels (WHOLE-TABLE OVERWRITE)

```sh
bash scripts/import-channels.sh <channels-json> [--container <name>] [--db new-api] [--user postgres] [--yes]
```

Behavior:

1. Auto-creates `backup-channels-<ts>.json` next to the input (whole-row dump of
   the target's current channels + abilities).
2. Shows a row-count plan (`target -> incoming`) and asks Y/n (skip with `--yes`).
3. In a single PG transaction: `TRUNCATE channels; TRUNCATE abilities;` →
   reload both via `json_populate_recordset(null::<table>, ...)` → reset
   `channels_id_seq` so future inserts don't collide.
4. **Whole-table overwrite** — rows that exist only in the target are DELETED.
   The auto-backup is your safety net.

Rows reload by column name (via `json_populate_recordset`), so reserved-word
columns (`group`, `key`) need no manual quoting and schema drift degrades
gracefully.

## Rollback channels

Re-run import on the auto-backup:

```sh
bash scripts/import-channels.sh path/to/backup-channels-<ts>.json --yes
```

---

# Shipping artifacts via OSS (oss-transfer.sh)

Packs an export directory into a `.tar` and uploads/downloads it through Aliyun
OSS using `ossutil` v2. Mirrors `scripts/pg-oss-transfer.sh`; bucket is fixed to
**`lingmiao-newapi`** (override with `OSS_BUCKET`), region `cn-beijing`.

```sh
bash scripts/oss-transfer.sh install                                  # install ossutil v2
bash scripts/oss-transfer.sh test                                     # probe AK/SK + R/W/D perms
bash scripts/oss-transfer.sh upload <AK> <SK> channels-20260624.tar ./out
bash scripts/oss-transfer.sh download <AK> <SK> channels-20260624.tar ./restore intranet
```

- AK/SK are read hidden (or from `OSS_AK` / `OSS_SK` env) — never written to disk
  or into any JSON.
- Upload defaults to the public endpoint; download defaults to the internal
  endpoint (faster / cheaper on same-region ECS).
- `download` strips the tar's top-level dir, so artifacts land directly under the
  target directory — ready to feed back into `import-channels.sh` / `import-pricing.sh`.

> ⚠ The uploaded tar carries plaintext API keys. Make sure the bucket's access is
> controlled, and clean up the local `/tmp/*.tar` after verifying.

## End-to-end channel migration

```sh
# source box
bash scripts/export-channels.sh --out ./out
bash scripts/oss-transfer.sh upload <AK> <SK> channels-$(date +%Y%m%d).tar ./out

# target box
bash scripts/oss-transfer.sh download <AK> <SK> channels-<date>.tar ./restore intranet
bash scripts/import-channels.sh ./restore/channels-<ts>.json --container <target-pg>
```
