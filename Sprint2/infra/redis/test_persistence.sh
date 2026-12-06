#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

export REDISCLI_AUTH="$(sed -n 's/^user app on >\([^ ]*\).*/\1/p' users.acl)"

rcli() {
    docker compose exec -T -e REDISCLI_AUTH redis \
        redis-cli --user app --raw "$@"
}

check() {
    if [[ "$1" != "$2"* ]]; then
        echo "FAIL: $3"
        exit 1
    fi
    echo "PASS: $3"
}

check "$(docker compose exec -T redis redis-cli PING)" \
    "NOAUTH" "Authentication required"

check "$(rcli PING)" "PONG" "Application authentication"

check "$(rcli SET db-study:test:acl OK EX 300)" \
    "OK" "Allowed key"

check "$(rcli SET forbidden:test OK)" \
    "NOPERM" "Forbidden key"

check "$(rcli CONFIG GET appendonly)" \
    "NOPERM" "Forbidden command"

check "$(rcli SET db-study:test:persistence saved EX 300)" \
    "OK" "Write persistent data"

sleep 2
docker compose restart redis
sleep 3

check "$(rcli GET db-study:test:persistence)" \
    "saved" "AOF recovery"

ttl="$(rcli TTL db-study:test:persistence)"
[[ "$ttl" -gt 0 && "$ttl" -lt 300 ]]
echo "PASS: TTL preserved ($ttl seconds)"

rcli DEL db-study:test:acl db-study:test:persistence

echo "ALL TESTS PASSED"
