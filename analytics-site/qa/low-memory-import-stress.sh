#!/usr/bin/env bash
# Only the disposable GitHub Actions fixture; never run against business data.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true ]] || { echo 'CI-only fixture'; exit 2; }
: "${ANALYTICS_FIXTURE_CONTAINER:?}" "${ANALYTICS_FIXTURE_PG_PORT:?}" "${ANALYTICS_FIXTURE_REDIS_PORT:?}" "${STRESS_ARTIFACT_DIR:?}"
[[ "$ANALYTICS_FIXTURE_PG_PORT" =~ ^[0-9]+$ && "$ANALYTICS_FIXTURE_REDIS_PORT" =~ ^[0-9]+$ ]]
export STRESS_ROWS=200000
export STRESS_FROM_EPOCH="$(python3 - <<'PY'
import datetime as d
tz=d.timezone(d.timedelta(hours=8))
yesterday=d.datetime.now(tz).date()-d.timedelta(days=1)
print(int(d.datetime.combine(yesterday,d.time(),tzinfo=tz).timestamp()))
PY
)"
mkdir -p "$STRESS_ARTIFACT_DIR"
export ANALYTICS_ADMIN_PASSWORD=isolated-ci-fixture-password
export ANALYTICS_MIRROR_PG_DSN="postgres://analytics_reader:ci-reader-password-only@127.0.0.1:${ANALYTICS_FIXTURE_PG_PORT}/analytics_fixture?sslmode=disable"
export ANALYTICS_REDIS_URL="redis://127.0.0.1:${ANALYTICS_FIXTURE_REDIS_PORT}/0"
docker exec -i "$ANALYTICS_FIXTURE_CONTAINER" psql -v ON_ERROR_STOP=1 -U fixture_admin -d analytics_fixture < analytics-site/qa/mirror-fixture.sql
docker exec -i "$ANALYTICS_FIXTURE_CONTAINER" psql -v ON_ERROR_STOP=1 -U fixture_admin -d analytics_fixture \
  -v from_epoch="$STRESS_FROM_EPOCH" -v row_count="$STRESS_ROWS" < analytics-site/qa/low-memory-fixture.sql
docker run -d --name analytics-low-memory-ci --label analytics.test=low-memory-ci \
  --network host --cpus=1 --memory=1g --memory-swap=1g --restart=no \
  -e ANALYTICS_MODE=mirror -e ANALYTICS_MIRROR_ACK=isolated-readonly -e ANALYTICS_LOCAL_SITE=ci-stress \
  -e ANALYTICS_MIRROR_PG_DSN -e ANALYTICS_REDIS_URL -e ANALYTICS_REDIS_NAMESPACE=ci-low-memory-stress \
  -e ANALYTICS_ADMIN_PASSWORD -e ANALYTICS_INSECURE_HTTP=1 -e ANALYTICS_INITIAL_DAYS=1 \
  -e ANALYTICS_DUCKDB_MEMORY_MB=400 -e ANALYTICS_DUCKDB_THREADS=1 -e ANALYTICS_DUCKDB_SPILL_MB=8192 \
  analytics-site:stress-test serve
python3 analytics-site/qa/low-memory-import-stress.py
