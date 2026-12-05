package mirror

import (
 "errors"
 "fmt"
 "math"
 "net/url"
 "path/filepath"
 "strconv"
 "strings"
)

// A single allowlist for persisted configuration and Portal metadata.
// Safety acknowledgements, physical mounts, and deployment limits cannot
// be granted by a web administrator. An operator may lock any other key.
type runtimeField struct{
 Key string `json:"key"`
 Group string `json:"group"`
 Label string `json:"label"`
 Default string `json:"-"`
 Apply string `json:"apply"`
 Kind string `json:"kind"`
 Secret bool `json:"secret"`
 Min int `json:"min,omitempty"`
 Max int `json:"max,omitempty"`
 Choices []string `json:"choices,omitempty"`
 Hint string `json:"hint,omitempty"`
}
func runtimeFields()[]runtimeField{
 f:=func(key,group,label,def,apply,kind string,secret bool,min,max int,choices []string,hint string)runtimeField{return runtimeField{"ANALYTICS_"+key,group,label,def,apply,kind,secret,min,max,choices,hint}}
 n:=func(key,group,label,def,apply string,min,max int)runtimeField{return f(key,group,label,def,apply,"integer",false,min,max,nil,"")}
 t:=func(key,group,label,def,apply string,secret bool,hint string)runtimeField{return f(key,group,label,def,apply,"text",secret,0,0,nil,hint)}
 b:=func(key,group,label,def,apply string)runtimeField{return f(key,group,label,def,apply,"choice",false,0,0,[]string{"0","1"},"")}
 return []runtimeField{
  t("MIRROR_PG_DSN","source","只读 PostgreSQL DSN","","restart",true,"仅允许当前逻辑数据源的凭据轮换；换库必须经过来源绑定。"),
  t("ENVIRONMENT_NAME","deployment","环境显示名称","","deployment",false,"最多 80 字符；仅用于页面展示，不参与来源绑定。"),
  t("LOCAL_SITE","source","稳定来源站点 ID","","deployment",false,"与数据仓库身份绑定，不可在线修改。"),
  b("INCLUDE_LOG_TEXT","source","保留有限脱敏日志文本","0","restart"),
  n("INITIAL_DAYS","source","首次初始化回看天数","30","initial",1,365),
  n("HISTORY_SCAN_DAYS","sync","历史修正扫描天数","30","restart",1,365),
  n("SYNC_INTERVAL_SECONDS","sync","同步间隔（秒）","120","hot",60,3600),
  n("CORRECTION_SECONDS","sync","近期修正窗口（秒）","300","hot",300,86400),
  n("IO_BYTES_PER_SEC","sync","应用估算 I/O 字节/秒","4000000","hot",1,1000000000),
  n("IO_OPS_PER_SEC","sync","应用操作数/秒（0=不限）","0","hot",0,100000),
  f("START_PAUSED","sync","首次初始化暂停普通同步","1","restart","choice",false,0,0,[]string{"0","1"},"仅空仓库且无持久启停记录时生效；正常重启恢复管理员最后确认的启停意图，维护/恢复安全门禁优先。"),
  n("CATCHUP_BATCH_SIZE","sync","快速追平默认批次","5000","restart",1,10000),
  n("CATCHUP_IO_BYTES_PER_SEC","sync","快速追平默认字节/秒","4000000","restart",1000000,16000000),
  f("RESOURCE_STRATEGY","resources","资源运行策略","stable","restart","choice",false,0,0,[]string{"stable","balanced","performance"},"稳定优先：共享单计算槽、主动回收、普通 DuckDB ≤256 MB；均衡：动态预算；性能：在已有资源约束下允许双通道并行。保存后重启生效。"),
  n("DUCKDB_MEMORY_MB","resources","管理端 DuckDB 内存 MB","400","hot",128,512),
  n("DUCKDB_THREADS","resources","管理端 DuckDB 线程","1","hot",1,4),
  n("DUCKDB_SPILL_MB","resources","管理端 DuckDB Spill MB","256","hot",256,65536),
  n("SELF_RANKING_MEMORY_MB","resources","对客 API DuckDB 内存 MB","128","restart",128,512),
  n("SELF_RANKING_SPILL_MB","resources","对客 API Spill MB","256","restart",256,8192),
  t("REDIS_URL","cache","Redis URL","","restart",true,"独立 Redis；切换后旧结果缓存不迁移。"),
  t("REDIS_NAMESPACE","cache","Redis 命名空间","","restart",false,"独立命名空间，避免跨站缓存冲突。"),
  f("SNAPSHOT_GC_MODE","resources","快照垃圾回收模式","preview","restart","choice",false,0,0,[]string{"off","preview","manual","auto"},"preview 只读检测（初次部署默认）；manual 启用明确预览确认后的回收；auto 启用定时回收。完成隔离验收后再开启物理删除。"),
  n("SNAPSHOT_GC_INTERVAL_SECONDS","resources","快照 GC 周期（秒）","600","restart",60,3600),
  n("SNAPSHOT_GC_BATCH","resources","快照 GC 单批文件上限","512","restart",64,2048),
  n("SNAPSHOT_GC_WARN_PERCENT","resources","磁盘预警水位（%）","75","restart",50,95),
  n("SNAPSHOT_GC_URGENT_PERCENT","resources","磁盘优先回收水位（%）","85","restart",55,98),
  b("AUTO_WARM_ENABLED","cache","自动预热","1","hot"),
  n("HISTORY_WARM_DAYS","cache","完整自然日预热天数","60","hot",0,365),
  n("HISTORY_CACHE_TTL_SECONDS","cache","固定历史缓存 TTL（秒）","2592000","hot",60,2592000),
  n("ROLLING_CACHE_TTL_SECONDS","cache","滚动窗口缓存 TTL（秒）","600","hot",30,86400),
  n("SELF_CACHE_TTL_SECONDS","cache","个人排行缓存 TTL（秒）","300","hot",30,86400),
  f("BACKUP_TARGET","backup","备份存储类型","none","restart","choice",false,0,0,[]string{"none","local","s3"},"COS、阿里云 OSS 均使用 S3 兼容方式，无需新增变量。"),
  t("BACKUP_LOCAL_DIR","backup","本地备份目录","/backup/analytics-site","restart",false,"需已挂载专用目录。"),
  t("BACKUP_STAGING_DIR","backup","归档临时目录","","restart",false,"空值使用程序默认位置。"),
  n("BACKUP_STAGING_MAX_MB","backup","归档临时容量上限 MiB","5120","restart",1,5120),
  t("BACKUP_S3_ENDPOINT","backup","COS / OSS / S3 Endpoint","","restart",false,"OSS 内网示例 https://s3.oss-cn-hangzhou-internal.aliyuncs.com，不带 Bucket 前缀；地域 cn-hangzhou，Path Style=false，需同地域 VPC 可达。"),
  t("BACKUP_S3_BUCKET","backup","Bucket（COS 含 APPID）","","restart",false,""),
  t("BACKUP_S3_PREFIX","backup","对象前缀","analytics-site","restart",false,""),
  t("BACKUP_S3_REGION","backup","地域","us-east-1","restart",false,""),
  t("BACKUP_S3_ACCESS_KEY","backup","SecretId / Access Key","","restart",true,"不回显。"),
  t("BACKUP_S3_SECRET_KEY","backup","SecretKey / Secret Key","","restart",true,"不回显。"),
  t("BACKUP_S3_SESSION_TOKEN","backup","临时 Session Token","","restart",true,""),
  f("BACKUP_S3_PATH_STYLE","backup","Path Style","true","restart","choice",false,0,0,[]string{"true","false"},"阿里云 OSS 必须 false（Virtual Hosted）；腾讯云 COS 通常也选 false。"),
  f("CUSTOMER_API_ENABLED","api","启用对客 API","","restart","choice",false,0,0,[]string{"0","1"},"个人排行与 Request ID 日志共用此开关。须完成两项部署验收；重启后按实际启用状态显示「API 服务」。"),
  t("CUSTOMER_API_AUTH_ORIGIN","api","New API 鉴权地址","","restart",false,"必须是与只读 PostgreSQL 数据源对应的同一 New API 实例；不接受客户端指定。"),
  t("CUSTOMER_API_SOURCE_FROM","api","已认证源数据保留起点","","restart",false,"YYYY-MM-DD，不等同于最早导入日。"),
  n("CUSTOMER_API_MAX_LAG_SECONDS","api","最大数据延迟（秒）","300","restart",30,3600),
  b("TRAFFIC_ENABLED","traffic","启用 NewAPI 模型调用趋势","0","restart"),
  t("TRAFFIC_ORIGIN","traffic","可信 NewAPI Origin","","deployment",false,"部署层固定，与当前数据源对应；HTTPS，不带路径或凭据。"),
  f("TRAFFIC_ALLOW_HTTP","traffic","允许受控内网 HTTP","0","deployment","choice",false,0,0,[]string{"0","1"},"仅受控 K8s 内网 Service 使用；管理员令牌将通过 HTTP 传输。"),
  t("TRAFFIC_USER_ID","traffic","NewAPI 管理员用户 ID","","restart",false,"必须与系统访问令牌所属管理员一致。"),
  t("TRAFFIC_ACCESS_TOKEN","traffic","NewAPI 管理员系统访问令牌","","restart",true,"不回显；填写原始令牌，不带 Bearer；不是模型调用令牌。"),
  b("SELF_RANKING_ENABLED","api","旧版个人排行开关","0","restart"),
  t("SELF_RANKING_AUTH_ORIGIN","api","旧版个人排行鉴权地址","","restart",false,"固定可信 origin，不接受客户端指定。"),
  t("SELF_RANKING_SOURCE_FROM","api","旧版个人排行保留起点","","restart",false,"YYYY-MM-DD，不等同于随意指定的最早导入日。"),
  t("SELF_RANKING_TRUSTED_SITES","api","可信来源站点列表","","restart",false,"逗号分隔；空值由服务采用本站 ID。"),
  t("SELF_RANKING_TIMEZONE","api","兼容接口业务时区","Asia/Shanghai","restart",false,"原接口契约，也用于解析个人排行的保留起点；Request ID 日志固定按北京时间解析。调整需重新对账。"),
  n("SELF_RANKING_MAX_LAG_SECONDS","api","旧版个人排行最大延迟（秒）","300","restart",30,3600),
  n("SELF_RANKING_HTTP_CONCURRENCY","api","个人排行 HTTP 最大并发","16","restart",1,64),
  n("SELF_RANKING_COLD_CONCURRENCY","api","个人排行冷查询最大并发","2","restart",1,4),
  n("SELF_RANKING_TIMEOUT_SECONDS","api","个人排行计算超时秒","25","restart",5,60),
  b("LOG_COMPAT_ENABLED","api","旧版 Request ID 日志开关","0","restart"),
  t("LOG_COMPAT_AUTH_ORIGIN","api","旧版日志兼容鉴权地址","","restart",false,""),
  t("LOG_COMPAT_SOURCE_FROM","api","旧版日志兼容保留起点","","restart",false,"YYYY-MM-DD"),
  n("LOG_COMPAT_MAX_LAG_SECONDS","api","旧版日志兼容最大延迟（秒）","300","restart",30,3600),
  t("ADMIN_PASSWORD","auth","分析站管理员密码","","restart",true,"至少16字符；重启后所有旧会话失效。"),
  t("EMBED_SKEY_SECRET","auth","旧版嵌入签名密钥","","restart",true,"已退役，仅兼容旧加密历史及部署锁。"),
  t("EMBED_PARENT_ORIGIN","auth","旧版嵌入 Origin","","restart",false,"已退役，仅兼容旧部署。"),
  f("CURRENCY_RATE","display","美元兑人民币","6.9","hot","decimal",false,0,1000,nil,"仅影响显示和导出。"),
  f("QUOTA_PER_UNIT","display","每美元额度单位","500000","hot","decimal",false,0,0,nil,"仅影响展示换算，不改变原始额度。"),
  t("MODE","deployment","运行模式","","deployment",false,""),
  t("MIRROR_ACK","deployment","镜像只读安全确认","","deployment",false,""),
  f("PG_MAINTENANCE_ENABLED","deployment","PG 在线维护执行","0","deployment","choice",false,0,0,[]string{"0","1"},"部署层开关；开启后任务结束不会关闭入口。每次确认时重新评估 PG 统计；只读健康检查不受影响。"),
  t("SELF_RANKING_ACK","deployment","个人排行隔离验收确认","","deployment",false,""),
  t("LOG_COMPAT_ACK","deployment","日志兼容脱敏验收确认","","deployment",false,""),
  t("DATA_DIR","deployment","固定主数据目录","/data","deployment",false,"恢复只替换主目录内的数据，不改变挂载路径。"),
  t("RESTORE_CONTROL_DIR","deployment","稳定数据卷管理目录","","deployment",false,"镜像模式下，旧配置 off 或空值自动使用固定主数据目录；无需单独开启恢复管理。"),
  t("LISTEN","deployment","监听地址",":3004","deployment",false,"与容器端口及健康检查联动。"),
  f("INSECURE_HTTP","deployment","允许非安全 Cookie","0","deployment","choice",false,0,0,[]string{"0","1"},"改为 1 会降低 Cookie 安全性，仅用于受控内网调试；不改变 PG 维护开关。修改后必须重启 analytics-site。"),
  t("CONFIG_DIR","deployment","稳定配置目录","","deployment",false,""),
  t("CONFIG_MASTER_KEY","deployment","配置加密主密钥","","deployment",true,"仅部署注入；不可在线读取或更改。"),
  t("CONFIG_LOCKED","deployment","部署锁定的配置项","","deployment",false,"逗号分隔环境变量名。"),
 }
}
const customerAPIEnabled = "ANALYTICS_CUSTOMER_API_ENABLED"

// 旧键继续用于读取已有部署和配置历史，不再作为两套在线设置呈现。
func sharedCustomerAPIKey(legacyKey string) string {
 switch legacyKey {
 case "ANALYTICS_SELF_RANKING_ENABLED", "ANALYTICS_LOG_COMPAT_ENABLED":
  return customerAPIEnabled
 case "ANALYTICS_SELF_RANKING_AUTH_ORIGIN", "ANALYTICS_LOG_COMPAT_AUTH_ORIGIN":
  return "ANALYTICS_CUSTOMER_API_AUTH_ORIGIN"
 case "ANALYTICS_SELF_RANKING_SOURCE_FROM", "ANALYTICS_LOG_COMPAT_SOURCE_FROM":
  return "ANALYTICS_CUSTOMER_API_SOURCE_FROM"
 case "ANALYTICS_SELF_RANKING_MAX_LAG_SECONDS", "ANALYTICS_LOG_COMPAT_MAX_LAG_SECONDS":
  return "ANALYTICS_CUSTOMER_API_MAX_LAG_SECONDS"
 default:
  return ""
 }
}

// 只有没有已启用的旧接口时，未配置统一开关才等同于关闭。
func customerAPISwitchValue(values map[string]string) string {
 if values[customerAPIEnabled]==""&&values["ANALYTICS_SELF_RANKING_ENABLED"]!="1"&&values["ANALYTICS_LOG_COMPAT_ENABLED"]!="1"{return "0"}
 return values[customerAPIEnabled]
}

func runtimeFieldMap()map[string]runtimeField{out:=map[string]runtimeField{};for _,f:=range runtimeFields(){out[f.Key]=f};return out}
func(f runtimeField) validate(v string)error{
 bad:=func()error{return fmt.Errorf("invalid %s",f.Key)}
 if len(v)>8192||strings.ContainsAny(v,"\x00\r\n"){return bad()}
 switch f.Kind{
 case "integer":
  n,e:=strconv.Atoi(v);if e!=nil||n<f.Min||n>f.Max{return bad()}
 case "decimal":
  n,e:=strconv.ParseFloat(v,64);if e!=nil||math.IsNaN(n)||math.IsInf(n,0)||n<=0||n>1e12||(f.Max>0&&n>float64(f.Max)){return bad()}
 case "choice":
  // 未配置统一开关时沿用旧部署；显式保存 0 时不走兼容回退。
  if f.Key==customerAPIEnabled&&v==""{return nil}
  for _,x:=range f.Choices{if v==x{return nil}};return bad()
 case "text":
  if (f.Key=="ANALYTICS_BACKUP_LOCAL_DIR"||f.Key=="ANALYTICS_BACKUP_STAGING_DIR")&&v!=""&&(!filepath.IsAbs(v)||filepath.Clean(v)!=v){return bad()}
  if v!=""{switch f.Key{
   case "ANALYTICS_CUSTOMER_API_AUTH_ORIGIN","ANALYTICS_SELF_RANKING_AUTH_ORIGIN","ANALYTICS_LOG_COMPAT_AUTH_ORIGIN","ANALYTICS_EMBED_PARENT_ORIGIN","ANALYTICS_BACKUP_S3_ENDPOINT":
    u,e:=url.Parse(v);if e!=nil||u==nil||u.Hostname()==""||(u.Scheme!="https"&&u.Scheme!="http")||u.User!=nil||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""{return bad()}
    if f.Key!="ANALYTICS_BACKUP_S3_ENDPOINT"&&(u.Path!=""&&u.Path!="/"){return bad()}
    if f.Key=="ANALYTICS_EMBED_PARENT_ORIGIN"&&u.Scheme!="https"{return bad()}
  }}
 default:return errors.New("unknown configuration type")
 }
 return nil
}
func runtimeEditable(f runtimeField)bool{return f.Apply!="deployment"}
