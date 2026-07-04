#!/usr/bin/env bash
# 由 backfill_monthly.sql 生成 50_backfill-cronjob.yaml 中的 ConfigMap 段，
# 保证 manifest 里内嵌的 SQL 与源文件逐字节一致，避免手工同步漂移。
# CronJob 段（concurrencyPolicy: Forbid、namespace log-site、history limit、
# 挂载、clickhouse-client 调用）固定不变，本脚本只重写 ConfigMap 段。
set -euo pipefail
cd "$(dirname "$0")"

SQL_FILE="../../scripts/backfill_monthly.sql"
OUT_FILE="50_backfill-cronjob.yaml"

if command -v kubectl >/dev/null 2>&1; then
  CONFIGMAP_YAML="$(kubectl create configmap ch-backfill-sql \
    --namespace log-site \
    --from-file=backfill_monthly.sql="${SQL_FILE}" \
    --dry-run=client -o yaml)"
else
  # 无 kubectl 时用 python 等价拼接（缩进规则与 kubectl 生成结果一致：
  # data.<key>: | 之后每行加 4 空格缩进，空行输出为空，不带尾随空格）。
  CONFIGMAP_YAML="$(python3 - "${SQL_FILE}" <<'PYEOF'
import sys

sql_path = sys.argv[1]
with open(sql_path, encoding="utf-8") as f:
    content = f.read()

lines = content.splitlines()
print("apiVersion: v1")
print("data:")
print("  backfill_monthly.sql: |")
for line in lines:
    print(("    " + line) if line else "")
print("kind: ConfigMap")
print("metadata:")
print("  name: ch-backfill-sql")
print("  namespace: log-site")
PYEOF
)"
fi

cat > "${OUT_FILE}" <<CRONJOB_EOF
${CONFIGMAP_YAML}
---
# 设计修订 v2：consume_log_monthly 无物化视图，此 CronJob 是该表唯一的定时刷新入口。
# concurrencyPolicy: Forbid 是硬约束——backfill_monthly.sql 是全表 TRUNCATE + INSERT，
# 两个实例并发执行会读到彼此清空后尚未重算完成的中间状态，绝不能并行。
apiVersion: batch/v1
kind: CronJob
metadata:
  name: ch-backfill-monthly
  namespace: log-site
spec:
  schedule: "0 * * * *" # 每小时执行一次，月度表数据延迟 = 本周期
  concurrencyPolicy: Forbid
  successfulJobsHistoryLimit: 3
  failedJobsHistoryLimit: 3
  jobTemplate:
    spec:
      backoffLimit: 2
      template:
        spec:
          restartPolicy: OnFailure
          containers:
            - name: ch-backfill
              image: clickhouse/clickhouse-server:24-alpine
              command: ["/bin/sh", "-c"]
              args:
                - |
                  set -e
                  clickhouse-client --host clickhouse --database logs --multiquery < /sql/backfill_monthly.sql
                  echo "backfill_monthly applied"
              volumeMounts:
                - { name: backfill-sql, mountPath: /sql }
          volumes:
            - name: backfill-sql
              configMap:
                name: ch-backfill-sql
CRONJOB_EOF

echo "已生成 ${OUT_FILE}"
