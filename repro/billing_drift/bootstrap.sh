#!/usr/bin/env bash
# 一键初始化断流计费复现环境(幂等,可重复执行)
#
# 做三件事:
#   1. 等两站 new-api 就绪
#   2. /api/setup 建 root(密码 12345678) + 开自用模式
#   3. 直插 channels + abilities + tokens(内存缓存未开,插库即生效)
#
# 用法: bash repro/billing_drift/bootstrap.sh
set -uo pipefail

PG=repro-pg
UP_DB=new-api-upstream
DOWN_DB=new-api-downstream
UP_TOKEN=upstreamtok0000000000000000000000
DOWN_TOKEN=downstreamtok00000000000000000000
MODEL=repro-model

psql_do() { docker exec "$PG" psql -U root -d "$1" -tAc "$2" 2>/dev/null; }

wait_ready() {
  local name=$1
  for _ in $(seq 1 40); do
    if docker exec "$name" wget -qO- http://localhost:3000/api/status 2>/dev/null | grep -q '"success"'; then
      echo "  [ok] $name ready"; return 0
    fi
    sleep 2
  done
  echo "  [!] $name not ready"; return 1
}

echo "[1/3] 等待两站就绪"
wait_ready repro-upstream || exit 1
wait_ready repro-downstream || exit 1

echo "[2/3] 初始化 root + 自用模式"
for site in repro-upstream repro-downstream; do
  r=$(docker exec "$site" wget -qO- \
      --post-data='{"username":"root","password":"12345678","confirmPassword":"12345678","SelfUseModeEnabled":true,"DemoSiteEnabled":false}' \
      --header='Content-Type: application/json' \
      http://localhost:3000/api/setup 2>/dev/null)
  echo "  $site: ${r:-already initialized}"
done

echo "[3/3] 配置渠道 + ability + 令牌"
# 上游: 渠道 -> mock ; 下游: 渠道 -> cut 代理, key 用上游令牌
seed() {
  local db=$1 name=$2 base_url=$3 chan_key=$4 tok=$5
  psql_do "$db" "
  INSERT INTO channels (type,key,status,name,base_url,models,\"group\",priority,weight,created_time)
  SELECT 1,'$chan_key',1,'$name','$base_url','$MODEL','default',0,0,extract(epoch from now())::bigint
  WHERE NOT EXISTS (SELECT 1 FROM channels WHERE name='$name');

  UPDATE channels SET key='$chan_key', base_url='$base_url' WHERE name='$name';

  INSERT INTO abilities (\"group\",model,channel_id,enabled,priority,weight)
  SELECT 'default','$MODEL',c.id,true,0,0 FROM channels c WHERE c.name='$name'
    AND NOT EXISTS (SELECT 1 FROM abilities a WHERE a.channel_id=c.id AND a.model='$MODEL');

  INSERT INTO tokens (user_id,key,status,name,expired_time,remain_quota,unlimited_quota,\"group\",created_time,accessed_time)
  SELECT 1,'$tok',1,'$name-tok',-1,500000000,true,'default',
         extract(epoch from now())::bigint, extract(epoch from now())::bigint
  WHERE NOT EXISTS (SELECT 1 FROM tokens WHERE key='$tok');
  " >/dev/null
  echo "  $db: channel=$name -> $base_url"
}

seed "$UP_DB"   to-mock "http://repro-mock:18080"  sk-mock       "$UP_TOKEN"
seed "$DOWN_DB" to-cut  "http://repro-cut:13003"   "sk-$UP_TOKEN" "$DOWN_TOKEN"

# 关键: 直插 channels/abilities 后必须重启, 否则分发层路由不认新渠道 -> 503 model_not_found
echo "[4/4] 重启两站以加载渠道路由"
docker restart repro-upstream repro-downstream >/dev/null 2>&1
wait_ready repro-upstream || exit 1
wait_ready repro-downstream || exit 1

echo
echo "=== 就绪 ==="
echo "下游 UI : http://localhost:13000  (root / 12345678)"
echo "上游 UI : http://localhost:13002"
echo "下游令牌: sk-$DOWN_TOKEN"
echo "上游令牌: sk-$UP_TOKEN"
echo
echo "触发复现:"
echo "  python repro/billing_drift/client_disconnect_test.py   # 客户端主动断开"
echo "  python repro/billing_drift/probe_timing.py 4           # cut 代理 + 时序测量"
