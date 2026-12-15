#!/bin/sh
set -eu
cd "$(dirname "$0")"
docker compose config -q
docker compose up -d --build
url() {
    printf 'http://%s' "$(docker compose port "$1" "$2")"
}
api=$(url api 8080)
grafana=$(url grafana 3000)
prom=$(url prometheus 9090)
if ! command -v curl >/dev/null; then
    echo "Для автоматической проверки готовности нужен curl." >&2
    exit 1
fi
echo "Ожидаю приложение, Grafana и первый сбор метрик..."
query='count(up == 1) == 5 and on() (pg_up == 1) and on() (mongodb_up == 1) and on() (redis_up == 1)'
attempt=0
until curl -fs --max-time 3 "$api/" >/dev/null &&
      curl -fs --max-time 3 "$grafana/api/health" >/dev/null &&
      curl -fsG --max-time 4 --data-urlencode "query=$query" "$prom/api/v1/query" | grep -q '"value":'; do
    attempt=$((attempt+1))
    if [ "$attempt" -ge 45 ]; then
        docker compose ps -a
        echo "Проверьте $prom/targets и docker compose logs --tail=50" >&2
        exit 1
    fi
    sleep 2
done
printf 'Приложение  %s\nGrafana     %s/d/service-center\nPrometheus  %s/targets\n' "$api" "$grafana" "$prom"
