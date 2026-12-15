#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
compose=(docker compose)
if [[ -n "${EXPERIMENTS_BASE_URL:-}" ]]; then
    base_url=$EXPERIMENTS_BASE_URL
else
    base_url="http://127.0.0.1:${EXPERIMENTS_HTTP_PORT:-18080}"
fi
workdir=$(mktemp -d)
restore_redis=false

cleanup() {
    local status=$?
    if "$restore_redis" && ! "${compose[@]}" start redis; then
        echo 'Не удалось восстановить Redis. Выполните docker compose start redis.' >&2
        status=1
    fi
    rm -rf -- "$workdir"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

request() {
    local endpoint=$1 expected=$2 output=$3 actual
    actual=$(curl -b "$workdir/cookies" --silent --show-error --connect-timeout 2 --max-time 12 \
        --output "$output" --write-out '%{http_code}' "$base_url/api/reports/$endpoint") || return 1
    if [[ "$actual" != "$expected" ]]; then
        printf '%s: ожидался HTTP %s, получен %s\n' "$endpoint" "$expected" "$actual" >&2
        return 1
    fi
}

command -v python3 >/dev/null
if [[ -z "$("${compose[@]}" ps --status running -q redis)" ]]; then
    echo 'Сначала запустите стенд командой docker compose up -d --build api.' >&2
    exit 1
fi

python3 -c 'import getpass, os, json; print(json.dumps(dict(login="manager", password=os.environ.get("CENTER_MANAGER_PASSWORD") or getpass.getpass())))' |
  curl -fsS -c "$workdir/cookies" -H 'Content-Type: application/json' --data-binary @- "$base_url/api/login" >/dev/null
request queue-load 200 "$workdir/queue-before.json"
request compatibility 200 "$workdir/before.json"
echo 'До отказа: оба отчёта вернули HTTP 200.'

restore_redis=true
"${compose[@]}" stop redis
request queue-load 503 "$workdir/error.json"
request compatibility 200 "$workdir/during.json"
python3 - "$workdir" <<'PY'
import json
from pathlib import Path
import sys

directory = Path(sys.argv[1])


def read(name):
    return json.loads((directory / name).read_text())


error = read("error.json")["error"]
if error["code"] != "storage_unavailable" or error["details"]["storage"] != "redis":
    sys.exit("Очередь вернула неожиданный код или источник ошибки")
before = read("before.json")
during = read("during.json")
if not isinstance(before.get("data"), list) or before != during:
    sys.exit("Отчёт совместимости изменился при отключении Redis")
PY
echo 'При отказе: очередь вернула HTTP 503, отчёт совместимости получен из MongoDB.'

"${compose[@]}" start redis
deadline=$((SECONDS + 45))
until request queue-load 200 "$workdir/queue-after.json" 2>"$workdir/retry.log"; do
    if (( SECONDS >= deadline )); then
        cat "$workdir/retry.log" >&2
        echo 'Очередь не восстановилась за отведённое время.' >&2
        exit 1
    fi
    sleep 1
done
request compatibility 200 "$workdir/after.json"
restore_redis=false
echo 'После восстановления: оба отчёта вернули HTTP 200.'
