# Analytics Site · K3s / Kuboard 部署

目标 namespace 为 `newapi-master`。以下是**首次部署或新名字迁移**的模板，不直接改现有 New API、PostgreSQL、Redis、Ingress 或其他分析站资源。先在镜像环境验收；这些文件不代表已获生产部署或 PG 写操作授权。

## 每台机器一套设置

只需复制本目录到目标 K3s 管理机（Python 3.9+、`kubectl`；若要从本机创建宿主目录还需 `ip`）。运行 `./install.sh`（或无参数运行 `python3 -I install.py`）即可打开中文菜单，用 **↑ / ↓** 选择、**Enter** 确认、**Esc** 返回。菜单会显示当前目标、未设置或已设置的项目，密码和密钥不会显示。选择集群后依次选 **设置或修改部署配置**、**检查安装目标**，确认要部署时再选 **安装或更新**；安装、卸载都要再输入完整目标确认。

```bash
./install.sh
```

### 默认增强终端界面

在终端直接运行 `./install.sh`。首次缺依赖时，会在 `${XDG_CACHE_HOME:-$HOME/.cache}/analytics-k3s-tui/` 创建独立 Python 环境，从 Python 包源安装固定版本的 `prompt_toolkit` 和 `wcwidth`，不修改系统 Python。之后复用本地环境；离线或安装失败自动回退到基础方向键菜单。运行 `./install.sh --basic-tui` 可跳过依赖安装并强制基础菜单；带业务参数的命令和非交互调用不自动联网安装。直接运行 `python3 install.py` 时只用该解释器已有的依赖。

增强界面在宽终端把配置状态和操作菜单并排显示，在窄终端上下排布。直接输入可筛选集群、命名空间、节点或操作；`Ctrl+U` 清除筛选，方向键与 Enter 选择。填写普通配置时可直接编辑默认值；密码不预填也不回显。配置完成返回主菜单，实际安装或更新时显示完整目标，只需输入 `APPLY`；卸载只需输入 `UNINSTALL`。

菜单默认按 context 与 namespace 分开保存配置，也可以指定已有配置目录。重开菜单会恢复上次选择的已有配置目录；旧版没有保存选择记录时，如默认目录下只有一个有效配置，会恢复它。恢复只读本地文件，不自动连接集群或安装。

「查看镜像 PG root 密码」只在增强终端里可用。先设置 PG 连接并确认实际目标是隔离测试集群，向导核对 kubeconfig context、namespace 身份和 PG 地址／库名后，只读取 New API 引用的 PG 连接信息。密码仅在全屏窗口临时显示，关窗即隐藏，不写入 YAML 或草稿，不检查密码是否已轮换。请勿录屏、截图或转发；若没有相同目标的 `root` 凭据，需要联系 DBA。

主菜单「查看分析站管理员密码」显示安装器保存的 `ANALYTICS_ADMIN_PASSWORD`，用来登录分析站管理页面，不是 PG 密码、New API SK 或配置加密主密钥。优先读取最近一次生成的本地部署配置；尚未生成 YAML 时读取已保存的草稿。确认后仅在增强终端全屏显示，按 Enter 或 Esc 隐藏，不读取集群 Secret，也不验证运行中的 Pod 是否已应用这份密码。

分步设置「管理入口：HTTPS / 内网 HTTP 调试」默认保留 Secure Cookie，即使 WAF 到 Pod 使用 HTTP 也不需要改变。正式分析站和测试镜像均可选择临时内网 HTTP 调试，须确认 NodePort 仅对受控管理网开放。管理入口的 Cookie 设置与 PG 写维护可分别配置。正式环境的维护入口可在 WAF 层终止 HTTPS。

保存 OSS 凭据后，向导会询问是否只读检查配置前缀下的备份，也可从主菜单「检查 OSS 既有备份」重试。选中备份只在私密配置目录写入 `oss-restore-plan.json`，不下载、不覆盖数据；实际恢复须按 [备份与恢复](../../docs/backup.md) 校验来源。

原有带参数命令仍可用于自动化或高级操作；实际操作前核对 `kubectl config get-contexts`：

```bash
# 示例值必须换成当前机器已经核实的 context。每个集群/环境用独立的私密目录。
CTX=your-verified-context
OUT="$HOME/.analytics-k3s/newapi-master"
mkdir -p -m 700 "$HOME/.analytics-k3s"
python3 -I install.py setup --context "$CTX" --namespace newapi-master --output "$OUT"
python3 -I install.py install --context "$CTX" --namespace newapi-master --output "$OUT"
# 上一命令只有检查，不创建资源。明确批准后才加 --apply，并输入提示中的完整目标。
python3 -I install.py install --context "$CTX" --namespace newapi-master --output "$OUT" --apply
python3 -I install.py status --context "$CTX" --namespace newapi-master --output "$OUT"
# 停流、暂停同步并等任务结束，明确批准后才卸载。默认不写集群，只有 --apply 才删除。
python3 -I install.py uninstall --context "$CTX" --namespace newapi-master --output "$OUT" --apply
```

| 每台机确认项 | 取得方式与注意事项 |
| --- | --- |
| context、namespace、节点 | 显式输入 context，默认 `newapi-master`；脚本读取 namespace UID 并绑定。候选节点来自该集群；单个可调度节点时默认选它。 |
| 环境 ID / 名称 | ID 用 `ANALYTICS_LOCAL_SITE`，旧卷须沿用原 ID；`ANALYTICS_ENVIRONMENT_NAME` 仅用于页面显示，可修改，不影响来源绑定。 |
| 镜像、数据目录和端口 | 优先输入带版本号的标签，例如 `仓库/analytics-site:v0.1.3`；安装器验证仓库清单后，同时保存可读版本和固定摘要，清单形如 `仓库/analytics-site:v0.1.3@sha256:...`。本地菜单显示版本号；未改版本时保留已核验摘要。已知摘要仍可直接输入，但不便于识别版本。标签通过本机 Docker Buildx 查清单，已知摘要不需要 Docker。与 New API 使用同一镜像站时，可核对并复用其拉取 Secret；凭据只在只读清单检查的临时目录里使用，不回显也不改本机登录。数据固定为宿主 `hostPath: /data/analytics-site`，容器挂载 `/data`，不作为问答项。管理 Service NodePort 固定 **32004**，同一个集群里不能给两个安装同时占用。确认节点防火墙不向公网开放。 |
| PG 主机、库名、用户名、密码 | `setup` 可查询明确选定的 PG Service，使用它的 DNS 和 Service 端口，不去读 NodePort。库名与只读账号可交互填写，也可输入完整 DSN 或通过 `--pg-secret 名称 --pg-secret-key SQL_DSN` 读取**明确指定的专用只读 Secret**。脚本不遍历 Secrets。选定并核对同命名空间 PG Service 后，可输入 `ROOT` 确认共用现有 `root`；只有来源地址、端口和库名一致时才会预填已发现的凭据（不回显）。查询 Service 本身拿不到数据库凭据；是否只读需 DBA 独立核验。经核对的同命名空间 PG Service 连接自动使用 `sslmode=disable`，向导不再询问；仅适用于受控内网。PG 启用了 TLS 时，可使用完整 DSN 显式指定 `sslmode=verify-full`。 |
| Redis | 向导优先发现并复用同 namespace Redis；核对 `New API` 明确引用的认证配置后，只读探测 TCP 端口、DB 数量和已有键的 DB。选择确认未被占用的非零 DB，另用分析站命名空间；不可连接时可手工指定已核对 URL，或明确选择安装独立 Redis。 |
| OSS | 默认关闭。可直接输入阿里云 OSS 原生 endpoint 域名（不含 Bucket 前缀），向导自动加 HTTPS 和 `s3.` 并推断签名地域；再填写 Bucket、隔离前缀、AK/SK；临时授权另填 Session Token。凭据不回显，不由脚本伪造。 |
| 管理密码 / 加密密钥 | 自动随机生成，重新配置时沿用原值。迁移旧卷首次设置时输入原主密钥，不要生成新值覆盖。 |

向导分开设置环境、节点、镜像、PG、Redis、OSS 地址与凭据、管理员凭据、对客 API、PG 写维护，以及可选的同步策略和账单显示，每项完成即保存 `draft.json`（权限 `0600`，可能包含凭据）。退出后选同一配置目录即可继续，出错不影响已保存项目；只在选择「生成部署 YAML」后更新部署文件，不自动应用。存在未生成的草稿时，安装会提示先生成，避免误用旧 YAML。

**部署环境和开关：**选择「正式分析站」时页面使用正式环境名称，但仍以只读方式连接业务 PG，内部 `ANALYTICS_MODE=mirror` 不是页面环境名称。新配置的对客 API 菜单默认选中开启；自动发现并预填同命名空间的 New API Service（核对 Pod selector 和端口），另填已核实的历史覆盖起点；正式环境的外部地址必须 HTTPS，同命名空间的明文 HTTP 则须明确确认走受控内部网络。鉴权转发请求人身份，不预置管理员 User ID 或 SK，明确确认排行和日志脱敏验收才会在 YAML 开启。只开启分析站入口，不替换 New API 原线路。旧配置和原非交互命令保持原开关，未配置的一律关闭。新建配置的 PG 写维护菜单默认选中开启，正式分析站和测试镜像都可设置；实际保存为开启前须确认目标和 DBA 授权，正式环境还须确认管理入口走受控 HTTPS。已有配置保留原值，非交互命令和手工模板不会自动启用。安装器不创建或授权 `root`。共用模式将现有凭据保存到私密部署配置和 Secret，维护无需再输入；专用账号模式的维护密码仍临时输入。成功后维护入口不关闭；下次确认时重新评估，只有当前统计支持的项目才执行。首次同步默认暂停，账单显示默认 quota 单位 `500000`、汇率 `6.9`，两项均可在向导中单独核对。

脚本在 `OUT` 生成 `settings.yaml`、`redis-rendered.yaml`、`app.yaml`，以及私密配置状态；含凭据的文件均以 `0600` 保存，不要打印或提交。已部署环境需改设置时重新 `setup`，保留原归属标记和凭据，再手动批准 `install --apply`。设置摘要变化会触发 StatefulSet 滚动重启；提交更新前先暂停同步并等待账单、导入、PG 维护等任务退出。脚本校验本地文件完整性和 Kubernetes 资源归属，避免覆盖其他环境的同名资源；安装先服务端 dry-run，再分批 `kubectl apply --server-side -f`。失败后用 `status` 核对实际完成的阶段，不盲目清理。未指定 `--apply` 不写集群。脚本不代理生产审批，不会执行 PG SQL；本次仅提供安装文件。

`install --apply --prepare-local-path` 仅在脚本所在机器的 IP 与选定节点匹配时创建新 hostPath，绝不递归修改旧目录；否则须先在目标节点准备好权限。卸载先等待分析站 Pod 退出，再移除本安装的服务和专用 Redis 工作负载，**保留 ConfigMap、Secrets、宿主数据目录、PG、New API、已有 Redis、OSS**。入口清单为独立文件，不由安装器自动启用。

Redis 的 **DB 0**、Service 的 **NodePort 未设置（有些工具显示为 0）**、进程实际配置的 **TCP `port=0`** 是三件事：选不同 DB 只隔离键空间，**不隔离内存、驱逐、`FLUSHALL` 或进程故障**；同 namespace 连接不需要 Redis NodePort；实际 TCP `port=0` 时不可复用，脚本不改动现有应用 Redis。只读探测需要 Redis 有单一就绪后端、相应的 Kubernetes 读取/exec 权限，以及 Redis 凭据能执行 `CONFIG GET port databases` 和 `INFO keyspace`；没有权限就提示人工核对或单独安装。

## 文件与配置

| 文件 | 用途 |
| --- | --- |
| `configmap.yaml` | 非敏感环境变量及逐项默认值；首次迁移必须填写稳定 `ANALYTICS_LOCAL_SITE`。 |
| `secret.example.yaml` | 空凭据模板，不可直接启动。真实文件可以用 `generate-secret.py` 生成。 |
| `statefulset.yaml` / `service.yaml` | 单副本、固定节点、独立 hostPath、固定 NodePort `32004` 和治理 headless Service。 |
| `redis.yaml` | 可选：独立认证 Redis、ClusterIP 和只允许分析站入站的 NetworkPolicy。已有专用实例时不使用。 |
| `ingress.example.yaml` | 可选：受控 HTTPS 管理入口模板。必须修改域名、IngressClass、TLS Secret，并配置 VPN 或管理网访问控制。 |

部署后的 Portal 保存值优先于部署默认值，除非该变量在 `ANALYTICS_CONFIG_LOCKED` 内。新清单锁定来源 DSN、管理员密码、Redis、日志文本、预热、备份目标及未验收的对客入口。启用预热或备份需明确调整部署配置，不会被旧仓库设置悄悄开启。修改 Secret/ConfigMap 后需按维护流程重启；环境变量不会动态注入在运行的 Pod。配置加密主密钥要单独保存，不能随意轮换或复制到其他仓库。管理端和对客入口默认不与主站共享认证。启用维护入口不会自动执行 SQL。

### 先准备 Secret

全新部署时，在仓库外、权限 `0700` 的私密目录运行，例如：

```bash
umask 077
private_dir=$(mktemp -d "$HOME/.analytics-k3s-private.XXXXXXXX")
python3 -I analytics-site/deploy/k3s/generate-secret.py \
  --namespace newapi-master --redis-namespace analytics-k3s-mirror \
  --output "$private_dir/analytics-secrets.yaml"
```

输出含两份 Secret；文件以 `0600` 创建，不会覆盖已有文件。随机生成管理员密码、32 字节 base64 主密钥和独立 Redis 密码；Redis 密码与分析站 URL 配对。若使用现有专用 Redis，填写它的真实 URL 并不要应用生成的 Redis Secret 或 `redis.yaml`。生产另生成一套，不能复用测试凭据或 Redis 命名空间。实际文件不要提交 Git、粘贴到聊天或抄入部署日志。

`ANALYTICS_MIRROR_PG_DSN` 建议填写目标管理员签发的专用只读连接串。若在向导显式选择共用 `root`，日常同步仍用只读事务，但 Secret 中的凭据拥有超级用户权限。目标 K3s PG 优先用已核实的 Service DNS 和 Service 端口 `5432`，不需要 NodePort；例如 `postgres.newapi-master.svc.cluster.local`（实际名称和 DNS 后缀以目标集群为准）。数据库 TLS 与浏览器经 WAF 的 HTTPS 相互独立。仅在确认分析站到同命名空间 PG Service 的路径受控时使用 `sslmode=disable`。跨网络连接使用 `sslmode=verify-full`；自签 CA 可由集群配置只读挂载，并通过 `sslrootcert` 指向容器内 CA 文件。部署模板不会创建 PG 角色或授予权限。对象存储 Access Key、临时 token 必须由服务方签发，不能本地猜造；嵌入签名密钥只在单独确认双端配置并验收后生成、注入。专用账号模式下，临时输入的维护密码不落 Secret。

### Kuboard / K3s 首次部署顺序

1. **核对集群和 namespace**：核对实际 kubeconfig context、节点、命名空间、目标 PG 数据库及 `public.logs` 来源。检查没有同名工作负载/Service、冲突 selector 或活跃旧写入者；不因同名或同 namespace 就认定是目标。
2. **准备仓库**：在选定节点，准备固定宿主目录 `/data/analytics-site`，校验真实路径不是符号链接，属主 UID/GID `65532:65532`，权限 `0700`，容量能容纳事实、账单、spill、归档和恢复副本。`hostPath: Directory` 不创建缺失路径，不跟随节点自动迁移；节点故障与备份恢复须预案。若集群 Pod Security 禁止 hostPath，选择已批准的 PVC/local PV 方案，不降低安全策略，也不把现有 PVC 原地改成 hostPath。
3. **准备凭据、缓存和配置**：创建核对后的 Secret、ConfigMap。手工部署先保持 `START_PAUSED=1`、`AUTO_WARM_ENABLED=0`、对客 API 关闭、`PG_MAINTENANCE_ENABLED=0`。启用独立 Redis 时先创建配套 Secret，再应用 `redis.yaml`，等待认证就绪，验证网络插件实际执行 NetworkPolicy。不要复用 New API 自身的 Redis。现有策略有 egress 限制时，仅放行必要 DNS、专用 Redis 和目标 PG；额外 HTTPS 对客鉴权、S3 另审。禁止给分析站 ServiceAccount 授予 Secret 读取、Pod exec 或管理员权限。
4. **配置镜像和工作负载**：在 `statefulset.yaml` 填已发布且验证可拉取的 `仓库/镜像:v版本号@sha256:...`（标签提供可读版本，摘要确保内容不可变）、实际 `kubernetes.io/hostname`，保留固定宿主目录 `/data/analytics-site`，保持 `configMapRef` / `secretKeyRef` 一致。私有仓库需要该 namespace 的 pull Secret。`service.yaml` 两段都须创建，治理 Service 用于 StatefulSet，管理端 Service 固定 NodePort `32004`、容器端口 `3004`，不接管主站域名。各集群须确认 `32004` 未被占用且防火墙只放行管理网段或受信 HTTPS 代理；NodePort 在集群节点侧监听，不要向公网放行。可在 Kuboard 逐项审阅后创建；先做镜像试点。禁止给同一数据目录启动第二个 Pod，故障时不要强删可能仍写入的老 Pod。
5. **验收再接入**：`/healthz` 用于启动和进程存活；`/readyz` 还要求快照与 Redis，不能证明来源绑定、覆盖或数据新鲜。空仓库且暂停时 Pod 可能 Running 但尚未 Ready，先用 **Pod** port-forward 看状态，例如 `kubectl --context "$CTX" -n newapi-master port-forward --address 127.0.0.1 pod/analytics-site-0 13004:3004`。正式管理入口用受控 HTTPS，保持 Secure cookie，使用独立域名的根路径；不要为公网或集群明文直连接口放开 Cookie。验证登录、配置中心、PG 只读诊断和来源指纹、快照覆盖及水位、账单金额和导出、Redis 缓存、Pod 资源与磁盘余量；高级功能分别验收。入口控制器的大文件超时和上传限制须按实际需求单独核验。

分析站默认请求 200m CPU（上限 1 CPU）和 1 GiB 内存，DuckDB 预算 400 MB / 1 线程、日常临时盘上限 4096 MB；一切以实际 cgroup 和硬件为准。`4000000` B/s 是应用估算节流，不是设备级 I/O 上限；维护式历史导入可绕过应用节流。真实历史导入、分区构建或归档前先验证物理盘限速与同时运行的 PG 负载；Pod `ephemeral-storage` 不限制 hostPath。生产上线前要做一份可恢复的分析站备份，并在隔离位置验收恢复。若选本地备份，先加独立可写备份卷，本模板不会自动加挂；对象备份则需独立 HTTPS 与访问权限。

### 从 Docker Compose 迁移与回退

1. 只读盘点实际 Compose 容器、卷挂载、当前活动根及 `CURRENT`、覆盖、同步水位、运行中的任务、稳定配置目录和主密钥。保留原镜像、原容器、原卷和配置。旧账单导出/任务记录与配置加密文件不在普通快照备份内；若要迁移，需单独盘点并在停写后安全复制对应文件，注意权限和原目录结构。
2. 先在镜像站准备独立目的目录并核对预检，不在生产执行。经授权后才暂停同步，等账单、写入、维护等全部结束，再**停止旧 Compose 分析站**；不要 `down -v`、删除源卷、停止 New API 或 PostgreSQL。不要把原 Compose 数据目录直接交给两个实例。
3. **换 PG 连接地址不等于换库，但会改变来源指纹。** Compose 若使用内网 IP:NodePort，改为 K3s Service DNS:5432 后不能直接复用 `SOURCE_IDENTITY`。按 [备份恢复与来源交接](../../docs/backup.md) 在独立目录用 `backup restore` → `backup prepare --expected-source ... --ack=same-source-lineage` 核验源快照和目标锚点；先在镜像演练，不手改来源绑定、`CURRENT` 或恢复标记。仅当地址、端口、库名、逻辑站点和活动根兼容才考虑停写后完整冷复制。迁移已加密配置要用原主密钥；生成器的随机主密钥仅用于新安装。
4. 在 K3s 挂载已验证的独立数据目录，以暂停状态启动。核对旧快照和账单一致，验证只读连接、安全入口和性能，之后经确认才恢复同步和切入。必要时使用分批限速增量追平；不盲目全量重导入。当前快照就绪不代表历史覆盖足够。
5. 回退先停 K3s 分析站并确认单写者已退出，再用原镜像、原 Compose 配置及原卷启动。保持两个 Redis 命名空间隔离；不要把 K3s 新写文件覆盖回旧卷。切入之后新增账单需单独清点，不在回退时自动丢弃或合并。

### 渲染脚本

`scripts/maintenance/deploy-analytics-site.sh` 默认离线渲染 StatefulSet 和两个 Service，不读取/生成 Secret、不部署 Redis，也不自动写 ConfigMap 或 Ingress。它会适配 namespace、名字、配置引用及容器端口；宿主目录固定。只有加 `--apply --context 已核实上下文` 才会进行服务端 dry-run 后尝试**创建新资源**，要求固定镜像摘要、已存在的 ConfigMap/Secret、唯一节点，并拒绝同名冲突；已有工作负载的滚动更新应单独审查，不能用该脚本覆盖。多对象创建可能部分成功，失败先核对实际资源归属再处理，不自动删除。上一级 PVC 示例是另一条部署路线，不与本目录 hostPath 清单混用。
