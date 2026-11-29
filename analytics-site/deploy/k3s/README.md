# Analytics Site · K3s / Kuboard 部署

本目录是独立的 hostPath 部署清单，直接在 Kuboard 中编辑 YAML 并提交，不依赖 Helm、Kustomize 或执行部署脚本。

| 文件 | 用途 |
| --- | --- |
| [statefulset.yaml](statefulset.yaml) | 单副本分析站、节点固定、hostPath、端口、资源预算、健康检查 |
| [service.yaml](service.yaml) | ClusterIP 内部服务 |
| [secret.example.yaml](secret.example.yaml) | 首次部署的 Secret 示例；凭据需由管理员填写，不可直接提交空值 |

## Kuboard 操作

1. 在 Kuboard 选择现有 New API namespace（示例为 `newapi-master`，以实际环境为准）。确认使用独立的数据目录和 Redis 实例，不复用 New API 自身的 Redis 缓存。
2. 在实际选定的宿主节点预先创建专用目录，确认归属 UID/GID 65532:65532，权限 0700。如果已有数据、配置或恢复快照，先核实目录及权限；不要递归修改其他服务目录。
3. 在 Kuboard 创建或核对已有 Secret。仅首次创建时复制 `secret.example.yaml`，修改 namespace、名称并在本地填写只读 PG DSN、稳定站点 ID、独立 Redis URL/namespace、管理员密码及配置加密主密钥。已有 Secret 不要用空白示例覆盖，也不要把实际 Secret 提交到 Git。
4. 复制 `statefulset.yaml`，修改下表中的实际部署值，再保存。复制 `service.yaml`，保持 namespace、工作负载名称/selector 和端口一致。两份清单均为普通 Kubernetes YAML，`# render:...` 仅是脚本定位用注释，Kuboard 可直接忽略。
5. 核对 Pod 调度节点、镜像、挂载目录、Service 端口及健康检查。用现有隔离测试路径或端口转发验证 Portal、同步和配置迁移。当前不自动修改 New API、Nginx 或启用新对客入口。

## 需要替换的示例值

| 参数 | 清单中的值 | 修改位置 |
| --- | --- | --- |
| Namespace | newapi-master | StatefulSet、Service、Secret |
| 工作负载名称 | analytics-site | StatefulSet name/serviceName/labels/selector、Service name/selector |
| 镜像 | registry.example.invalid/new-api/analytics-site:replace-me | StatefulSet containers.image，填写实际发布的镜像及 tag |
| 宿主节点 | replace-with-node-hostname | StatefulSet nodeSelector 的 kubernetes.io/hostname |
| 宿主数据目录 | /data/analytics-site | StatefulSet hostPath.path |
| Secret | analytics-site-mirror | Secret name、StatefulSet envFrom.secretRef |
| 端口 | 3004 | containerPort、ANALYTICS_LISTEN、Service port |

`/data` 是容器内固定挂载点，配置中心稳定目录 `/data/.runtime-config` 与原有备份/恢复机制保持一致。业务参数默认通过 Portal 配置中心调整；需要重新启动的配置在 Portal 保存后，通过 Kuboard 对原 StatefulSet 执行重启/滚动更新使其生效。保留原主密钥和 hostPath。不会因更新镜像而重新创建数据目录。

默认保持单副本、1 CPU / 1GiB、非 root 用户、只读根文件系统、独立 Redis、ClusterIP；`/healthz` 用于启动和管理端健康检查，数据就绪另行核对。依然是明确授权的只读镜像模式。节点不可任意迁移，已有 PVC 或其他 hostPath 不得直接覆盖。

## 可选脚本入口

`scripts/maintenance/deploy-analytics-site.sh` 读取本目录的 StatefulSet 和 Service 清单，按参数替换示例值。默认将两份 YAML 用文档分隔符连接并输出，不写入集群，也可直接复制输出到 Kuboard。显式 `--apply` 才执行已有命名空间、Secret、节点及存储一致性检查和服务端 dry-run 后提交。不创建或修改 Secret，也不创建 Redis。

```bash
bash scripts/maintenance/deploy-analytics-site.sh \
  --namespace newapi-master \
  --image YOUR_REGISTRY/analytics-site:YOUR_TAG \
  --node YOUR_NODE \
  --host-path /data/analytics-site \
  --secret analytics-site-mirror \
  --port 3004
```

上一级 `k8s.example.yaml` 与 `k8s.local-storage.example.yaml` 为另一套 PVC/静态 local PV 存储示例，只用于选择 PVC 路线的独立部署，不与本目录的 hostPath 清单混用。

## 从 Docker Compose 迁移到 K3s（停服交接）

1. 记录旧容器版本、PG 来源与稳定站点 ID、Redis namespace、当前快照和覆盖水位。确认 `/data/.runtime-config`、原主密钥、活动目录指针和未完成任务状态。不要把真实环境变量或 Secret 输出到共享日志。
2. 先暂停同步，等待写任务、追平、账单和维护结束；如有 PG 维护锁，先按原核验流程解锁。停止旧分析站容器，避免双写同一 hostPath。保留旧容器与数据卷供回退。
3. 在独立目标节点创建新目录，按现有数据备份、校验、暂存、来源绑定、重启启用流程恢复。对象备份需先隔离演练通过；原 tar.gz 保留。仓库备份不含运行配置、账单或密钥，须单独安全保存/恢复原配置目录与对应主密钥；不得将测试配置覆盖生产。若跨宿主复制稳定配置，先核实绝对路径、来源、未核验维护记录和部署锁定值；不盲目复制活动目录指针。
4. 按本目录三个独立 YAML 在 Kuboard 创建目标 Secret、StatefulSet 和 Service，实际 namespace 以集群为准（会议记录为 new-api-master，模板为 newapi-master）；统一替换。新分析站只启动一个副本，使用独立 Redis。PG 维护默认可见，执行必须使用正确 HTTPS 入口。通过既有可信 Nginx/Ingress 终止 TLS、覆盖转发协议并限制内部直连；参见 [PG 维护说明](../../docs/pg-health.md)。不新增集群级 RBAC，不挂载 kubectl kubeconfig。
5. 先以隔离管理入口验收健康检查、资源预算、来源指纹、覆盖范围、追平、账单预览下载、备份恢复和配置生效状态。未完成兼容验收前保留原 API 路由，不开启对客兼容开关。
6. 回退：停止目标 StatefulSet，核实无在途写任务，旧数据卷及原环境变量未被覆盖时恢复旧 Compose 服务，核对快照及来源后手工恢复同步。严禁两个分析站同时写同一仓库。生产操作由管理员另行批准。

### PG 容器管理边界

同 namespace 不意味着有权限进入 PG Pod。SQL 参数检查与表级候选回退在 Portal 完成；全局 PG 参数、连接池环境变量、/dev/shm 和重启仍由管理员通过 Kuboard 或已验证脚本实施。不要向分析站授予 pods/exec、Secret 读取、Deployment patch 或集群管理员权限来绕过维护授权。若后续批准有限执行代理，应独立 ServiceAccount、固定目标白名单、短时授权、预检/回退/审计，先隔离验收，不能用任意 shell 或 SQL。
