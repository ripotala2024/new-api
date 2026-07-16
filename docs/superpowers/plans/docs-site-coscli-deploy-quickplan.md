# docs-site coscli 部署脚本 — quickplan

设计：docs/superpowers/specs/2026-07-16-docs-site-coscli-deploy-design.md

## 做什么
新建 `docs-site/deploy.sh`，把多站产物 coscli 镜像同步到对应 bucket，index.html 落到 bucket 根。

## 改哪些文件
- 新增 `docs-site/deploy.sh`（可执行 bash）

## 关键点
- 映射：lingmiao→lingmiao-docs-1362340643，zyapi→zyapi-docs-1362340643
- 无参=两站全传；带站名=单站；非法站名报错退出
- 每站：build:sites → 校验 index.html → 高风险提示 → coscli sync dist-sites/<site>/ cos://<bucket>/ --delete -r
- 结尾 / 保证内容传到根；--delete 镜像同步
- set -euo pipefail，任一失败即中止

## 验证方式
- bash -n 语法检查
- ./deploy.sh badname 确认报错退出
- 真实上传由用户手动验证（避免误删远端）
