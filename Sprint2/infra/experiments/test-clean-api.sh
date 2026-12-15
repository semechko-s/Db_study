#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"
command -v python3 >/dev/null
command -v curl >/dev/null
docker info --format '{{.ServerVersion}}' >/dev/null

# Compose allocates a free loopback port and uses only this run's volumes.
export COMPOSE_PROJECT_NAME="service-center-api-check-$(python3 -c 'import uuid; print(uuid.uuid4().hex)')"
export EXPERIMENTS_HTTP_PORT=0
compose=(docker compose)
sql=("${compose[@]}" exec -T postgres psql -XqAt -v ON_ERROR_STOP=1 -U lab -d service_center)

cleanup() {
    local status=$?
    if (( status != 0 )); then
        "${compose[@]}" ps -a >&2 || true
        "${compose[@]}" logs --tail 60 >&2 || true
    fi
    "${compose[@]}" down --volumes --remove-orphans || status=1
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"${compose[@]}" up -d --build api
export CENTER_MANAGER_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(24))')
printf '%s\n' "$CENTER_MANAGER_PASSWORD" | docker compose exec -T api service-center init-manager
"${sql[@]}" < ../../test/request_lifecycle_checks.sql
ids=$("${sql[@]}" < ../../api/seed_demo.sql)
"${compose[@]}" exec -T -e "API_DEMO_IDS=$ids" mongo mongosh --quiet --norc --file /dev/stdin < ../../api/seed_demo.js
export EXPERIMENTS_BASE_URL="http://$("${compose[@]}" port api 8080)"

python3 -E - "$EXPERIMENTS_BASE_URL" "$ids" <<'PY'
import json
import subprocess
import os
import secrets
from urllib.request import build_opener, HTTPCookieProcessor
manager = build_opener(HTTPCookieProcessor())
operator = build_opener(HTTPCookieProcessor())
import sys
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

base_url, raw_ids = sys.argv[1:]
ids = json.loads(raw_ids)


def sql(statement):
    return subprocess.check_output(
        ["docker", "compose", "exec", "-T", "postgres", "psql", "-XqAt",
         "-v", "ON_ERROR_STOP=1", "-U", "lab", "-d", "service_center", "-c", statement],
        text=True,
    ).strip()


def request(path, expected, data=None, client=None):
    client = client or (operator if path.startswith("/api/queue/") else manager)
    payload = json.dumps(data).encode() if data is not None else None
    headers = {"Content-Type": "application/json"} if payload is not None else {}
    try:
        response = client.open(Request(base_url + path, data=payload, headers=headers), timeout=12)
    except HTTPError as error:
        response = error
    with response:
        body = response.read()
        if response.code != expected:
            raise RuntimeError(f"{path}: expected HTTP {expected}, got {response.code}: {body!r}")
    print(f"PASS HTTP {expected} {path}")
    return body if path == "/openapi.yaml" else json.loads(body)


deadline = time.monotonic() + 45
while True:
    try:
        if b"openapi:" not in request("/openapi.yaml", 200):
            raise RuntimeError("The OpenAPI contract was not served")
        break
    except URLError:
        if time.monotonic() >= deadline:
            raise
        time.sleep(1)

request("/api/login", 200, dict(login="manager", password=os.environ["CENTER_MANAGER_PASSWORD"]))
op_id = request("/api/center/action", 200, dict(action="staff", name="Test", role="Оператор"))["id"]
credentials = dict(login="operator", password=secrets.token_urlsafe(24))
request("/api/access", 200, dict(employee=op_id, **credentials))
request("/api/login", 200, credentials, operator)
request_id = ids["request_id"]
employee_id = ids["employee_id"]
task = {"request_id": request_id, "priority": 1}
assert request("/api/queue/enqueue", 201, task)["status"] == "queued"
request("/api/queue/enqueue", 409, task)
assert request("/api/reports/queue-load", 200)["pending_total"] == 1
assert request("/api/queue/claim", 200, {"employee_id": employee_id}) == {
    "request_id": request_id, "employee_id": employee_id, "status": "claimed"
}
request("/api/queue/claim", 409, {"employee_id": employee_id})
assert request("/api/reports/queue-load", 200)["pending_total"] == 0
compatibility = request("/api/reports/compatibility", 200)
assert len(compatibility["data"]) == 1 and compatibility["data"][0]["part_count"] == 1
assert request("/api/reports/compatibility", 200) == compatibility
assert request("/api/reports/payments?from=2026-10-01&to=2026-11-01", 200)["data"][0]["revenue"] == "100.00"
progress = request("/api/reports/repair-progress?limit=1", 200)["data"][0]
assert progress["request_id"] == request_id
assert all(progress[key] == 1 for key in ("work_count", "repair_count", "completed_repairs", "diagnostic_report_count", "event_count"))
request("/api/queue/enqueue", 400, {"request_id": -1, "priority": 1})
assert sql(f"SELECT employee_id FROM master_assignment WHERE request_id={request_id} AND is_active") == str(employee_id)
print("PASS: активное назначение сохранено в PostgreSQL.")

# Simulate a successful SQL commit followed by a failed Redis update.
retry_id = int(sql(
    "INSERT INTO request(equipment_id, description) "
    f"SELECT equipment_id, 'Проверка повтора назначения' FROM request WHERE id={request_id} RETURNING id"
))
request("/api/queue/enqueue", 201, {"request_id": retry_id, "priority": 1})
assignment_id = sql(
    f"INSERT INTO master_assignment(request_id, employee_id) VALUES ({retry_id}, {employee_id}) RETURNING id"
)
assert request("/api/queue/claim", 200, {"employee_id": employee_id})["request_id"] == retry_id
assert sql(f"SELECT id FROM master_assignment WHERE request_id={retry_id} AND is_active") == assignment_id
assert request("/api/reports/queue-load", 200)["pending_total"] == 0
print("PASS: повтор использовал прежнее назначение и снял задачу из Redis.")
PY

./test-redis-outage.sh
echo 'PASS: чистый стенд, жизненный цикл заявки, шесть HTTP-операций и восстановление Redis.'
