---
name: new-api-config-migrate
description: Export and import New API configuration between PostgreSQL deployments — both "group + pricing" (the options table) AND "channels" (the channels + abilities tables, including upstream API keys and the routing map). Use this skill whenever the user wants to migrate, copy, clone, snapshot, sync, back up, or move grouping/pricing/ratio data OR channel/provider data of a New API instance — including phrases like "把渠道导出来"、"迁移渠道配置"、"渠道和价格一起搬"、"把分组定价导出来"、"分组迁移"、"价格表导到新环境"、"导出 group ratio"、"克隆一份定价配置"、"new-api 换数据库"、"渠道密钥迁移" — even if the user does not say "skill" or "import/export". Talks to the PostgreSQL container directly (no HTTP), produces JSON + SQL artifacts, auto-backs up the target before overwriting, and can pack the artifacts and ship them through Aliyun OSS (bucket lingmiao-newapi) via the bundled oss-transfer.sh.
---

# new-api-config-migrate

Migrates New API configuration between two PostgreSQL deployments by reading and
writing the database directly. No HTTP, no admin token, no service restart — the
running server picks up new values on its periodic reload.

Two independent capabilities:

- **Group + pricing** — operates on the `options` table (white-listed keys). See
  `export-pricing.sh` / `import-pricing.sh`. Picked up via `SyncOptions` (~10s).
- **Channels** — operates on the `channels` + `abilities` tables (whole-table).
  See `export-channels.sh` / `import-channels.sh`.

**Recommended entry point: `migrate.sh`** — a wizard/menu front end that also runs
standalone (outside this skill). Its `export-all` / `import-all` commands bundle
**all** sections into a single timestamped **`new-api-config-<ts>.tar.gz`** archive
(with a `manifest.json` index inside), so a full config move is one export and one
import. The export flow optionally uploads the archive to Aliyun OSS; the import flow
can list archives in the bucket newest-first, download a chosen one, and import it in
one go. Each section keeps its own artifact format and its own import semantics.
Adding a new section later (tokens, model mappings, …) means dropping in its
export/import scripts and adding one line to the registry in `export-all.sh` — the
bundle format does not change.

Plus `oss-transfer.sh` (`list` / `upload` / `download` / `fetch` / `test`) to ship
the archive through Aliyun OSS.

## When to use

Trigger signals:

- "把分组和价格导出来 / 导到另一个库"
- "把渠道 / 渠道密钥导出来 / 迁移渠道配置"
- "渠道和价格一起搬到新环境"
- "迁移 New API 定价 / 模型倍率到新环境"
- "备份一下分组配置 / 渠道配置"
- "新部署一台 new-api，把现网的价格 / 渠道搬过去"
- "把导出的东西传到 OSS"

Do **not** use for: user data, log data, token/redemption data, or non-PostgreSQL backends.

## Two scopes

| Scope | Tables | Scripts | Import semantics |
|---|---|---|---|
| Group + pricing | `options` (white-list) | `export-pricing.sh` / `import-pricing.sh` | per-key upsert |
| Channels | `channels` + `abilities` | `export-channels.sh` / `import-channels.sh` | **whole-table overwrite** |

The two are independent — run either or both. Channel import is a full overwrite
(truncate + reload + id-sequence reset); pricing import is a scoped per-key
upsert. Both auto-back up the target first.

## White-listed keys

Only these `options.key` rows are touched. Anything else in `options` is never read or written.

| Category | Keys |
|---|---|
| Group definition | `UserUsableGroups`, `TagUsableGroups`, `AutoGroups` |
| Group ratio | `GroupRatio`, `GroupGroupRatio`, `TopupGroupRatio` |
| Model price / ratio | `ModelRatio`, `ModelPrice`, `CompletionRatio`, `CacheRatio`, `CreateCacheRatio`, `ImageRatio`, `AudioRatio`, `AudioCompletionRatio`, `DynamicPricing` |
| Tiered billing expression | `billing_setting.billing_mode`, `billing_setting.billing_expr` |

The list lives in `scripts/keys.txt` — single source of truth. Update it if New API adds new pricing keys.

## Files

```
new-api-config-migrate/
├── SKILL.md
├── README.md
└── scripts/
    ├── keys.txt              # pricing white-list — one option key per line
    ├── _lib.sh               # shared helpers (container detect, preflight, tty)
    ├── detect-container.sh   # locate/select target postgres container
    ├── migrate.sh            # ★ wizard/menu front end + subcommands (recommended)
    ├── export-all.sh         # bundle: export every section -> new-api-config-<ts>.tar.gz (+ manifest inside)
    ├── import-all.sh         # bundle: import every section from a tar.gz/dir/manifest (own semantics each)
    ├── export-pricing.sh     # pricing: dump white-list keys -> JSON + SQL
    ├── import-pricing.sh     # pricing: restore JSON onto target (auto-backup first)
    ├── export-channels.sh    # channels: dump channels + abilities -> JSON
    ├── import-channels.sh    # channels: whole-table overwrite (auto-backup + seq reset)
    └── oss-transfer.sh       # list/upload/download/fetch archive via Aliyun OSS (lingmiao-newapi)
```

## Workflow

### Recommended: one-shot archive (all sections, optional OSS)

```
# interactive menu (also works standalone, outside the skill)
bash scripts/migrate.sh

# or non-interactive
bash scripts/migrate.sh export-all [--container <name>] [--db <db>] [--user <user>] [--out <dir>]
bash scripts/migrate.sh import-all <archive.tar.gz|bundle-dir|manifest.json> [--container <name>] [--db <db>] [--user <user>] [--yes]
```

`export-all` builds the bundle, writes a `manifest.json` index, then packs
everything into a single **`new-api-config-<ts>.tar.gz`** and removes the bundle
dir — the only local artifact is the archive (intermediate JSON/SQL/summary files
are not surfaced). The archive path is printed on stdout so callers can capture it.

The menu's **export** flow then asks whether to upload the archive to OSS; on yes it
reads `OSS_AK`/`OSS_SK` (or prompts hidden) and uploads. The menu's **import** flow
is OSS-first: enter credentials → it lists every archive in the bucket newest-first
→ pick a number → it downloads that archive → `import-all` shows the per-section plan
(row counts + import mode) and asks for one confirmation → applies.

manifest shape:

```json
{
  "format": "new-api-config-bundle", "version": 1,
  "exported_at": "…Z", "source": { "container": "…", "db": "new-api", "user": "…" },
  "sections": [
    { "name": "pricing",  "file": "pricing-<ts>.json",  "importer": "import-pricing.sh",
      "import_mode": "whitelist-upsert",      "counts": { "options": 15 } },
    { "name": "channels", "file": "channels-<ts>.json", "importer": "import-channels.sh",
      "import_mode": "whole-table-overwrite", "counts": { "channels": 98, "abilities": 1109 } }
  ]
}
```

`import-all` accepts a `.tar.gz` (extracts to a temp dir), a bundle directory, or a
manifest path. It reads the manifest and drives each section's own importer in order,
each keeping its original semantics (pricing = scoped per-key upsert, channels =
whole-table overwrite) and its own auto-backup. When importing from an archive, the
temp extraction is cleaned on exit but rollback backups are first rescued next to the
source archive. `--yes` skips the confirmation.

The per-section commands below remain available for single-scope operations.

### 1. Export (pricing only)

```
bash scripts/export-pricing.sh [--container <name>] [--db <db>] [--user <user>] [--out <dir>]
```

If `--container` is omitted, `detect-container.sh` scans `docker ps` for a postgres container; if multiple, it prompts to pick one. Defaults: `--db new-api`, `--user postgres`, `--out ./out`.

Outputs in `--out`:

- `pricing-<YYYYMMDD-HHMMSS>.json` — `{ "exported_at", "source", "options": [{key,value}, ...] }` (primary)
- `pricing-<YYYYMMDD-HHMMSS>.sql` — `INSERT ... ON CONFLICT ("key") DO UPDATE` for every key (fallback)
- `pricing-<YYYYMMDD-HHMMSS>.summary.txt` — per-key length / preview, for eyeballing

### 2. Transport

Up to the user — `scp`, git, etc. Skill makes no assumption.

### 3. Import (full overwrite of white-listed keys)

```
bash scripts/import-pricing.sh <json-file> [--container <name>] [--db <db>] [--user <user>] [--yes]
```

Steps:

1. Detect / confirm target container.
2. **Auto-backup** every white-listed key currently present in target → `backup-<YYYYMMDD-HHMMSS>.json` next to the input JSON. No opt-out.
3. Diff preview per key: `[ADD]` / `[UPDATE]` / `[UNCHANGED]`. Without `--yes`, ask Y/n.
4. Apply in a single transaction: `BEGIN; INSERT ... ON CONFLICT ("key") DO UPDATE; COMMIT;`. Keys present only in target are left alone — scope is **exactly** the imported keys.
5. Print backup path. Roll back with `import-pricing.sh backup-<ts>.json`.

Running gateway picks up changes within `SyncOptions` interval. No container restart needed.

## Channel workflow

### Export channels

```
bash scripts/export-channels.sh [--container <name>] [--db <db>] [--user <user>] [--out <dir>]
```

Dumps `channels` (incl. **plaintext api keys**) and `abilities` (routing map) as
whole rows. Outputs in `--out`:

- `channels-<YYYYMMDD-HHMMSS>.json` — `{exported_at, source, counts, channels[], abilities[]}` (primary)
- `channels-<YYYYMMDD-HHMMSS>.summary.txt` — per-channel id/type/status/model-count/name, **key masked**

### Import channels (whole-table overwrite)

```
bash scripts/import-channels.sh <channels-json> [--container <name>] [--db <db>] [--user <user>] [--yes] [--rewrite-url <host:port>|auto]
```

Steps:

1. Detect / confirm target container.
2. **Auto-backup** the target's current channels + abilities (whole rows) → `backup-channels-<ts>.json`. No opt-out.
3. Row-count plan (`target -> incoming`). Without `--yes`, ask Y/n.
4. **Internal channel URL rewrite** — if any channel's `base_url` contains the internal host `172.16.0.5:23000`, the affected channels are listed and their host:port can be replaced in one shot:
   - `--rewrite-url <host:port>` — replace with this explicit value.
   - `--rewrite-url auto` — auto-detect the in-cluster Service address of cch when it runs in k8s on this machine (e.g. `app.cch-master.svc.cluster.local:3000`) and use it. Under `--yes`, errors out if detection fails (never silently writes the internal address).
   - Interactive (no flag) — if cch is detected in k8s, the detected address is offered as the default suggestion: press Enter to accept, type a new address to override, or type `-` to skip. If not detected, falls back to a manual prompt (Enter = skip).
   - `--yes` without `--rewrite-url` and internal channels present → errors out, prompting to pass `--rewrite-url <host:port>` or `auto`.
5. Single transaction: `TRUNCATE channels; TRUNCATE abilities;` → reload both via `json_populate_recordset(null::<table>, ...)` → `setval` reset of `channels_id_seq`; `COMMIT`.
6. **Whole-table overwrite** — rows present only in the target are DELETED. Roll back with `import-channels.sh backup-channels-<ts>.json --yes`.

k8s detection (`detect_cch_k8s_addr` in `_lib.sh`) is read-only (`kubectl get`): it finds a namespace whose name contains `cch`, picks the business Service in it (excluding postgres/redis/etc.), and builds `<svc>.<ns>.svc.cluster.local:<port>`. Any failure (no kubectl, no match) silently yields empty — it never interrupts the import.

### Ship the archive via OSS

```
bash scripts/oss-transfer.sh install                                      # install ossutil v2
bash scripts/oss-transfer.sh test                                         # probe AK/SK + R/W/D perms
bash scripts/oss-transfer.sh list     <AK> <SK> [internet|intranet]       # list archives newest-first
bash scripts/oss-transfer.sh upload   <AK> <SK> "" new-api-config-<ts>.tar.gz   # file source uploads as-is
bash scripts/oss-transfer.sh fetch    <AK> <SK> <name> <dir> [net]        # download archive only (no extract)
bash scripts/oss-transfer.sh download <AK> <SK> <name> ./restore intranet # download + extract
```

`upload` takes either a file (an existing archive — uploaded as-is, name preserved)
or a directory (packed to `tar.gz` first). `list` prints object names on stdout
newest-first (a numbered list goes to stderr) — this drives the menu's version
picker. `fetch` only downloads the raw archive (used by the import flow so
`import-all` does the extraction and rescues rollback backups). Bucket fixed to
`lingmiao-newapi` (override with `OSS_BUCKET`), region `cn-beijing`. AK/SK read
hidden or from `OSS_AK`/`OSS_SK` env — never written to disk. Mirrors
`scripts/pg-oss-transfer.sh`.

## Safety properties

- `key` is a PG reserved word — every raw SQL always quotes it as `"key"`. Verified against `service/group_rename_test.go` which does the same.
- Auto-backup is unconditional; rollback is symmetric (re-run `import-pricing.sh` on the backup).
- The white-list is the boundary — nothing outside it is touched, even if accidentally present in the input JSON. The scripts skip unknown keys with a warning.
- Single transaction — partial writes never land.
- Idempotent — re-importing the same JSON is a no-op (`[UNCHANGED]` on every row).

### Channel-specific

- `channels` columns `group`/`key` are PG reserved words; `json_populate_recordset` maps by column name so no manual quoting is needed and schema drift degrades gracefully.
- Whole-table overwrite is wrapped in one transaction (`TRUNCATE` + reload + `setval`) — all-or-nothing.
- `channels_id_seq` is reset to `MAX(id)` after reload, so the target's next new channel won't collide on id.
- Auto-backup before overwrite is unconditional; rollback is symmetric (re-run `import-channels.sh` on the backup).
- ⚠ The channel export JSON (and the OSS tar built from it) carries **plaintext API keys**. The summary masks them; the JSON does not. Guard and delete after use.

## Examples

**Snapshot before a risky tweak**

```
bash scripts/export-pricing.sh --out ./snapshots
# … fiddle in admin UI …
bash scripts/import-pricing.sh ./snapshots/pricing-20250522-1430.json --yes
```

**Clone prod pricing to staging**

```
# on prod box
bash scripts/export-pricing.sh --container prod-pg --db new-api --out /tmp/migrate
scp /tmp/migrate/pricing-*.json staging-host:/tmp/

# on staging box
bash scripts/import-pricing.sh /tmp/pricing-20250522-1430.json --container staging-pg --db new-api
```

**SQL fallback when Docker isn't available on the target**

```
# generated alongside JSON
psql -h <host> -U postgres -d new-api -f pricing-20250522-1430.sql
```

(SQL has the same `ON CONFLICT` semantics as the script, but skips the auto-backup. Use only when needed.)

## Edge cases

- **Empty value**: a key may legitimately store `""` (empty JSON map). Preserved verbatim.
- **Missing key in source**: not exported, hence not imported, hence target's value (if any) survives. To force-clear, manually add `{"key": "...", "value": ""}` to the JSON before import.
- **billing_setting.* keys**: these dotted keys go through New API's `config.GlobalConfig` dispatch on reload — same `SyncOptions` path, no special handling needed.
- **Non-UTF8 / multiline values**: JSON encoding handles them. The SQL fallback uses `pg_dump`-style `E'...'` escaping via `psql` `\copy` semantics — see `scripts/export-pricing.sh` for the exact form.
