---
name: ops-site-dingtalk-publish
description: Publish the native ops-site DingTalk miniapp through the official DingTalk Design CLI. Use when the user asks to release, upload, preview, generate a preview QR code, verify, or standardize the DingTalk miniapp publishing workflow in new-api.
---

# ops-site DingTalk miniapp publish

This skill is the standard release workflow for the native miniapp in
`ops-site/dingtalk-miniapp`.

## Required workflow

1. Run the preflight check.
2. Run the miniapp lint script.
3. Generate a DingTalk preview package when the user asks for a preview or when release verification requires it.
4. Run the external upload only after the user has explicitly requested publishing and the command includes `--yes`.
5. Report the command outcome, DingTalk version output, and any unresolved setup requirement. Never print API tokens or AppSecrets.

The implementation script is:

```text
.claude/skills/ops-site-dingtalk-publish/scripts/publish.sh
```

The mirrored Codex location is:

```text
.agents/skills/ops-site-dingtalk-publish/scripts/publish.sh
```

## Standard commands

Run from the repository root:

```bash
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh check
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh lint
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh preview
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh publish --yes
```

Use `--allow-dirty` only when the user explicitly wants to publish uncommitted miniapp changes. Use `--skip-lint` only when a prior lint result is available for the exact same source state.

## Credentials

The CLI reads `miniAppId` and `token` from the ignored local
`ops-site/dingtalk-miniapp/ding.config.json`. For CI or one-off releases, pass
them through environment variables or flags:

```bash
DINGTALK_MINI_APP_ID=... DINGTALK_API_TOKEN=... \
  bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh preview
```

The script never writes credentials to Git and does not echo them. The Go service
credentials used by the running miniapp are separate and stay in server-side
environment variables.

## Preflight rules

The check verifies:

- Node.js, npm and the global `ding` CLI are available.
- The miniapp JSON files parse.
- Node.js is at least 12.15.
- `app.js` has an HTTPS API URL, a non-placeholder host and a configured CorpId.
- The miniapp source is committed unless `--allow-dirty` is present.
- DingTalk credentials are available for preview or upload.

The script runs `npm run lint` before preview or upload. The local lint script
checks every JavaScript file without adding a dependency.

## DingTalk CLI boundary

The DingTalk CLI handles miniapp preview and upload. The Go service still owns API
authentication, RBAC, and Docker image construction. This skill never puts
`OPS_DINGTALK_CLIENT_SECRET`, station SKs, or other server secrets into the
miniapp package.
