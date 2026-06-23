# New-API 数据迁移流程

将一套 New-API 部署(docker-compose + PostgreSQL 15 + Redis)从源机器迁移到目标机器。核心是把 PG 物理数据目录打包,经阿里云 OSS 中转,在目标机解压还原。

配套脚本(仓库 `scripts/` 下):

- `scripts/pg-oss-transfer.sh` — ossutil v2 一体化工具:安装 / 自检 / 打包上传 / 下载解压
- `scripts/pg-archive-benchmark.sh` — 压缩/解压耗时基准(可选,用于评估)

环境前提:

- 部署目录 `/home/newapi/new-api`,`docker-compose.yml` 中 PG 卷映射为 `./data/postgres:/var/lib/postgresql/data`
- 源端与目标端 PG **大版本必须一致**(本项目为 PostgreSQL 15)。物理数据目录不能跨大版本恢复。
- OSS:bucket `lingmiao-qianyi`,region `cn-beijing`(北京)。源端上传走公网,目标端下载默认走内网。

---

## 关键原则:停机保证一致性

PG 的物理数据目录(`data/postgres`)在数据库**运行时**直接打包,得到的是“崩溃一致”快照(相当于断电瞬间的状态)。这种包可以恢复,PG 启动时会自动做 WAL 回放,但存在小概率的不一致风险。

正式迁移**务必先停 PG 容器再打包**,得到干净一致的数据目录:

```bash
cd /home/newapi/new-api
docker compose stop postgres
```

如果只是测试打包/传输耗时、不要求可恢复,可以不停机。

> 另一种更稳的方案是逻辑备份 `pg_dump`(跨版本兼容、体积小),但恢复慢、大库耗时长。本流程采用物理目录打包,适合同版本、追求快速还原的场景。

---

## 一、源端:打包并上传

### 1. 安装 ossutil(首次)

```bash
cd /home/newapi/new-api
./scripts/pg-oss-transfer.sh install
```

下载并安装 ossutil v2 到 `/usr/local/bin/ossutil`。已安装可跳过。

### 2. 校验 OSS 凭证与权限(推荐)

正式传输前先确认 AK/SK 可用、具备读写删权限:

```bash
./scripts/pg-oss-transfer.sh test
```

向导式输入 AK/SK 后,脚本会写入一个小测试对象 → 列举 → 读回校验 → 删除清理,四步全过才算通过。AK/SK 输入后会回显遮蔽值(头尾各 4 位)与长度,便于核对。

### 3. 停机并打包上传

```bash
docker compose stop postgres                       # 停 PG 保证一致性
./scripts/pg-oss-transfer.sh upload                # 全向导
# 或三参数直传: ./scripts/pg-oss-transfer.sh upload <AK> <SK> pg-20260623.tar
docker compose start postgres                      # 打包完成后立即恢复源端服务
```

`upload` 会:

1. 把 `./data/postgres` 打包成 `/tmp/<文件名>.tar`(不压缩,纯 tar,IO 最快)
2. 上传到 `oss://lingmiao-qianyi/<文件名>.tar`
3. 分别打印**打包耗时**、**传输耗时**、**合计耗时**与吞吐量

记下你设定的 tar 文件名,目标端要用。

> 参考基准(4.8G 数据目录、4C8G 机器):纯 tar 打包约 49 秒(~100 MB/s),解压约 52 秒。传输时间取决于带宽。

---

## 二、目标端:下载并还原

### 1. 准备目标机

确保目标机已安装 Docker 与 ossutil,并已放好 New-API 的 `docker-compose.yml`(PG 版本须为 15)。

```bash
cd /home/newapi/new-api
./scripts/pg-oss-transfer.sh install               # 如未安装 ossutil
```

### 2. 确保目标 PG 未运行且目录为空

物理目录恢复要求目标 `data/postgres` 为空,避免与残留数据冲突:

```bash
docker compose down                                # 或至少 stop postgres
# 若 data/postgres 已有内容且确认可丢弃,先备份再清空:
# mv data/postgres data/postgres.bak.$(date +%s)
```

### 3. 下载并解压

```bash
./scripts/pg-oss-transfer.sh download
# 或直传: ./scripts/pg-oss-transfer.sh download <AK> <SK> pg-20260623.tar /home/newapi/new-api/data/postgres intranet
```

向导依次询问:AK / SK / 源 tar 文件名 / 目标目录(默认 `/home/newapi/new-api/data/postgres`)/ 网络类型(默认 `intranet` 内网)。

`download` 会从 OSS 内网拉取 tar 并解压到目标目录,打印**下载耗时**与**解压耗时**。脚本会自动处理包内顶层的 `postgres/` 目录,使内容正确落到目标目录下。

### 4. 启动并验证

```bash
docker compose up -d
docker compose logs -f postgres                    # 观察是否正常启动、WAL 回放是否完成
```

健康检查通过后,访问应用确认数据完整:

```bash
curl -s http://localhost:3000/api/status
```

---

## 三、迁移后检查清单

- [ ] 目标端 PG 容器正常启动,日志无 `PANIC` / `FATAL`
- [ ] 应用 `/api/status` 返回 `"success": true`
- [ ] 登录后台,抽查用户数、渠道、日志等关键数据是否完整
- [ ] Redis 若也迁移,确认 `data/redis` 已同步(本流程未涵盖,Redis 多为缓存可重建)
- [ ] 源端服务已恢复(若只是复制而非下线)或已按计划下线
- [ ] 清理两端 `/tmp` 下的临时 tar 包
- [ ] 清理 OSS 上的中转 tar 对象(避免占用存储与泄露数据)

---

## 四、注意事项

- **PG 版本一致**:源端与目标端 PostgreSQL 大版本必须相同(15),否则物理目录无法启动。跨版本迁移须改用 `pg_dump` / `pg_restore`。
- **凭证安全**:`pg-oss-transfer.sh` 不把 AK/SK 写入任何配置文件,仅在运行时通过命令行参数传给 ossutil。避免用第三种「命令行直传」方式长期使用(会进 shell 历史)。重复使用建议放仓库外的 `~/.oss_cred`(权限 600)并 `source`。
- **数据敏感性**:tar 包含完整数据库(用户、密钥、账单),属高度敏感。传输完成后务必清理 OSS 对象与本地临时文件。
- **磁盘空间**:打包与解压各需约等于数据目录大小的额外空间(4.8G 数据约需预留 5G+)。
- **停机窗口**:正式迁移的停机时长 ≈ 打包时间 + 传输时间;若需缩短,可考虑 `pg_basebackup` 在线物理备份(本流程未涵盖)。

---

## 附:仅评估耗时(不迁移)

只想测打包/压缩/解压耗时,用基准脚本,不经过 OSS:

```bash
./scripts/pg-archive-benchmark.sh compress          # 默认 zstd -19;-l 3 更快;-m gzip 也可
./scripts/pg-archive-benchmark.sh extract -f <压缩包> -C /tmp/restore
```
