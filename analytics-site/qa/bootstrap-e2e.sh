#!/usr/bin/env bash
# Isolated CI fixture only. Never use a real production DSN in this script.
set -euo pipefail
: "${ANALYTICS_FIXTURE_CONTAINER:?}" "${ANALYTICS_MIRROR_PG_DSN:?}" "${ANALYTICS_TARGET_PG_DSN:?}" "${ANALYTICS_REDIS_URL:?}" "${ANALYTICS_ADMIN_PASSWORD:?}"
work="$(mktemp -d)"
seed="$work/seed"
target="$work/target"
name="analytics-bootstrap-ci"
cleanup() {
  docker logs "$name" 2>/dev/null || true
  docker rm -f -v "$name" >/dev/null 2>&1 || true
  sudo rm -rf -- "$work"
}
trap cleanup EXIT
sudo install -d -m 0700 -o 65532 -g 65532 "$seed" "$target"
# Make the selected cutoff exclusive: row id=4 already exists in the frozen
# fixture but is deliberately outside the seed, so online catch-up must fetch it.
stamp="$(docker exec "$ANALYTICS_FIXTURE_CONTAINER" psql -At -U fixture_admin -d analytics_fixture -c 'SELECT created_at FROM logs WHERE id=4')"
[[ "$stamp" =~ ^[0-9]+$ ]]
to="$(date -u -d "@$stamp" +%Y-%m-%dT%H:%M:%SZ)"
from="$(date -u -d "@$((stamp-86400))" +%Y-%m-%dT%H:%M:%SZ)"
export ANALYTICS_LOCAL_SITE=ci-fixture
run_seed() {
  docker run --rm --network host -v "$1:/data" -e ANALYTICS_LOCAL_SITE \
    -e ANALYTICS_MIRROR_PG_DSN analytics-site:mirror-test "${@:2}"
}
run_seed "$seed" bootstrap build --from "$from" --to "$to" --ack=frozen-backup \
  --batch-size 1 --memory-mb 400 --threads 1 --spill-mb 256 > "$work/meta.json"
run_seed "$seed" bootstrap verify > "$work/verify.json"
python3 - "$work/verify.json" <<'PY'
import json,sys
m=json.load(open(sys.argv[1]))
assert m["logical_rows"]=={"common":3,"login":1,"drawing":1,"task":1},m
assert m["source_rows"]==m["logical_rows"]
assert len(m["anchors"])==5,m
PY
# Copy to a different directory; verify package integrity before handoff.
sudo cp -a "$seed/." "$target/"
run_seed "$target" bootstrap verify >/dev/null
expected="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["source_identity"])' "$work/verify.json")"
export ANALYTICS_MIRROR_PG_DSN="$ANALYTICS_TARGET_PG_DSN"
if run_seed "$target" bootstrap rebind --expected-source wrong --ack=same-source-lineage; then
  echo 'wrong source identity was accepted' >&2; exit 1
fi
run_seed "$target" bootstrap rebind --expected-source "$expected" --ack=same-source-lineage
run_seed "$target" bootstrap verify >/dev/null
docker run -d --name "$name" --network host --cpus=1 --memory=1g \
  -v "$target:/data" -e ANALYTICS_LISTEN=:3005 \
  -e ANALYTICS_MODE=mirror -e ANALYTICS_MIRROR_ACK=isolated-readonly -e ANALYTICS_LOCAL_SITE \
  -e ANALYTICS_MIRROR_PG_DSN -e ANALYTICS_REDIS_URL -e ANALYTICS_REDIS_NAMESPACE=ci-bootstrap \
  -e ANALYTICS_ADMIN_PASSWORD -e ANALYTICS_INSECURE_HTTP=1 \
  analytics-site:mirror-test serve
ANALYTICS_E2E_URL=http://127.0.0.1:3005 ANALYTICS_BOOTSTRAP_META="$work/verify.json" \
  python3 analytics-site/qa/mirror-e2e.py bootstrap

# Abrupt process termination on the isolated fixture, never on production.
# Verify both enabled recovery and explicit operator pause across SIGKILL.
docker kill --signal=KILL "$name" >/dev/null
docker start "$name" >/dev/null
ANALYTICS_E2E_URL=http://127.0.0.1:3005 python3 analytics-site/qa/mirror-e2e.py restart-enabled
docker kill --signal=KILL "$name" >/dev/null
docker start "$name" >/dev/null
ANALYTICS_E2E_URL=http://127.0.0.1:3005 python3 analytics-site/qa/mirror-e2e.py restart-paused
