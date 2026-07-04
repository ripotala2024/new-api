# log-site — 多区域站消费日志中心

本仓内子项目，承载中心 ClickHouse + Metabase 的 k3s 部署与各业务站 Vector 采集配置。
业务站代码改动（Log.Site 字段）在主仓 common/ 与 model/，不在此目录。

- deploy/k8s/     — 中心侧 k3s manifest（ClickHouse / Metabase / init Job / ConfigMap）
- deploy/k8s/ddl/ — ClickHouse 建表 SQL（幂等，无物化视图，月度表由 backfill CronJob 驱动）
- deploy/vector/  — 各业务站 Vector 采集配置与 k3s manifest
