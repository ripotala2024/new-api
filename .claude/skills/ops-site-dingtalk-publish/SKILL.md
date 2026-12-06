---
name: ops-site-dingtalk-publish
description: Publish the native ops-site DingTalk miniapp through the official DingTalk Design CLI using the project .env configuration. Use when the user asks to release, upload, preview, generate a preview QR code, verify, or standardize the DingTalk miniapp publishing workflow in new-api.
---

# ops-site DingTalk miniapp publish

This skill is the standard release workflow for the native miniapp in
`ops-site/dingtalk-miniapp`.

## Required workflow

1. Read `ops-site/dingtalk-miniapp/.env` locally. Do not ask the user to put credentials in JSON.
2. Run the preflight check.
3. Run the miniapp lint script.
4. Generate a DingTalk preview package when the user asks for a preview or when release verification requires it.
5. Run the external upload only after the user has explicitly requested publishing and the command includes `--yes`.
6. Report the command outcome and DingTalk version output. Never print API tokens, AppSecrets, or server SKs.

## Standard commands

Run from the repository root:

```bash
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh check
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh lint
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh preview
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh publish --yes
```

Use `--allow-dirty` only when the user explicitly wants to publish uncommitted miniapp changes. Use `--skip-lint` only when a prior lint result is available for the exact same source state.

## Configuration

The only persistent release configuration is:

```text
ops-site/dingtalk-miniapp/.env
```

Start from `.env.example`:

```bash
cp ops-site/dingtalk-miniapp/.env.example ops-site/dingtalk-miniapp/.env
```

Required values are:

- `DINGTALK_API_BASE_URL`
- `DINGTALK_CORP_ID`
- `DINGTALK_MINI_APP_ID`
- `DINGTALK_API_TOKEN`

For preview/upload, the wrapper stages only runtime files in a disposable project and passes the CLI token as an argument; it never writes a publishing token into the staged project. Local dev/lint temporarily generate and restore metadata. Those generated files must never be committed. GitHub Actions uses four repository secrets only on main, previews on relevant main pushes and requires explicit manual confirmation for upload.

## Preflight rules

The check verifies:

- Node.js, npm and the global `ding` CLI are available.
- The miniapp JSON metadata parses.
- Node.js is at least 12.15.
- `.env.example`, `app.js.template`, and the temporary-config runner exist.
- The miniapp source is committed unless `--allow-dirty` is present.
- `.env` and `ding.config.json` are not tracked.
- HTTPS API URL, CorpId, miniAppId, and CLI token are available before preview or upload.

The script runs `npm run lint` before preview or upload. The local lint script checks every JavaScript file without adding a dependency.

## DingTalk CLI boundary

The DingTalk CLI handles miniapp preview and upload. The Go service still owns API
authentication, RBAC, and Docker image construction. This skill never puts
`OPS_DINGTALK_CLIENT_SECRET`, station SKs, or other server secrets into the
miniapp package.
