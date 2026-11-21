# ops-site DingTalk miniapp publish skill

Use this skill when a DingTalk miniapp release needs a repeatable preflight,
lint, preview, or upload action.

The script is intentionally explicit about the external upload:

```bash
bash scripts/publish.sh check
bash scripts/publish.sh lint
bash scripts/publish.sh preview
bash scripts/publish.sh publish --yes
```

Run it from the repository root through either mirrored skill path:

```bash
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh publish --yes
bash .agents/skills/ops-site-dingtalk-publish/scripts/publish.sh publish --yes
```

Configure `ding.config.json` locally or provide
`DINGTALK_MINI_APP_ID` and `DINGTALK_API_TOKEN`. Never commit the local config
or put the server-side AppSecret in the miniapp project.
