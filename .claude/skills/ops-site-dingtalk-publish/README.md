# ops-site DingTalk miniapp publish skill

Use this skill when a DingTalk miniapp release needs a repeatable preflight,
lint, preview, or upload action.

The persistent configuration is `ops-site/dingtalk-miniapp/.env`:

```bash
cp ops-site/dingtalk-miniapp/.env.example ops-site/dingtalk-miniapp/.env
```

Run the standard actions from the repository root:

```bash
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh check
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh lint
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh preview
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh publish --yes
```

The DingTalk CLI requires runtime metadata. The miniapp wrapper generates that
metadata temporarily from `.env` and removes it after the command. No persistent
credential JSON is used.
