# КТ-08 — HTTP API (Аня)

Код: `../mongo_db/api.go` и `api_reports.go`. Используются `net/http`, существующие отчёт MongoDB, cache-aside и атомарная очередь Redis.

| Endpoint | Бизнес-задача | Хранилища |
|---|---|---|
| `POST /api/queue/enqueue` | Поставить активную заявку в очередь | PostgreSQL + Redis |
| `POST /api/queue/claim` | Выдать следующую задачу мастеру | PostgreSQL + Redis |
| `GET /api/reports/compatibility` | Число совместимых запчастей по моделям | MongoDB + Redis |
| `GET /api/reports/payments` | Выручка по месяцам и накопительный итог | PostgreSQL |
| `GET /api/reports/queue-load` | Ожидающие задачи по приоритетам | Redis |
| `GET /api/reports/repair-progress` | Работы, ремонты, протоколы и события заявок | PostgreSQL + MongoDB |

Два изменяющих состояние действия и четыре аналитических отчёта. CRUD и `/health` не учитываются. Контракт: [openapi.yaml](openapi.yaml). Все примеры: [requests.http](requests.http).

## Подготовка и запуск

Для проверки из чистого окружения запустите `./test-clean-api.sh` из `Sprint2/infra/experiments`. Скрипт создаёт учебные базы, применяет миграции, загружает связанные данные и проверяет API. [Стенд Docker Compose](../infra/experiments/README.md)

Нужны Go 1.21+, PostgreSQL, MongoDB, Redis, `psql`, `mongosh`, `golang-migrate`. Роли и `Sprint2/.env` настроить по [инструкции безопасности](../security/README.md). Ресурсоёмкие стенды прошлых спринтов не нужны.

Из корня репозитория создать отдельную демонстрационную базу:

```bash
cd Sprint2
make up DB=service_center_api_demo
```

Права приложения на новую базу выдать от владельца таблиц:

```bash
(
  set -a
  source .env
  set +a
  export PGPASSWORD="$MIGRATOR_PASSWORD"
  psql -h "${PSQL_HOST:-localhost}" -p "${PSQL_PORT:-5432}" \
    -U "${PSQL_USER:-service_migrator}" -d service_center_api_demo \
    -v ON_ERROR_STOP=1 <<'SQL'
GRANT CONNECT ON DATABASE service_center_api_demo TO service_app;
GRANT USAGE ON SCHEMA public TO service_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO service_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO service_app;
SQL
)
```

Создать конфигурацию, заменить `CHANGE_ME` в `api/.env` на пароль `service_app` (спецсимволы URL кодируются):

```bash
test -f api/.env || cp api/.env.example api/.env
chmod 600 api/.env
```

После редактирования файла:

```bash
set -a
source api/.env
set +a
cd infra/redis
test -f users.acl || sed "s/CHANGE_ME/$(openssl rand -hex 24)/" users.acl.example > users.acl
docker compose up -d redis
export REDISCLI_AUTH="$(sed -n 's/^user app on >\([^ ]*\).*/\1/p' users.acl)"
export REDIS_URL="redis://app:${REDISCLI_AUTH}@127.0.0.1:6379/0"
cd ../../mongo_db
go mod download
go run .
python3 ../api/seed_demo.py
go run . compatibility-report-invalidate
go run . serve
```

MongoDB должна работать по `MONGODB_URI`. Старый `users.acl` должен содержать разрешения очереди из актуального `users.acl.example`; после их добавления Redis перезапускают. Пароль сохраняют свой.

`MONGO_APP_DATABASE` задаёт базу API и CLI-отчётов (по умолчанию `service_center`). Генератор добавляет новую заявку, мастера, ремонт, оплату 100.00 за октябрь 2026 года и связанные документы MongoDB. Он не очищает данные; повторный запуск добавляет новый набор. Выведенные ID подставить в примеры запросов.

## Демонстрация

В другом терминале, с ID из генератора:

```bash
request_id=1
employee_id=1
curl -i http://127.0.0.1:8080/api/queue/enqueue -H 'Content-Type: application/json' -d "{\"request_id\":$request_id,\"priority\":1}"
curl -i http://127.0.0.1:8080/api/reports/queue-load
curl -i http://127.0.0.1:8080/api/queue/claim -H 'Content-Type: application/json' -d "{\"employee_id\":$employee_id}"
curl -i http://127.0.0.1:8080/api/reports/compatibility
curl -i http://127.0.0.1:8080/api/reports/compatibility
curl -i 'http://127.0.0.1:8080/api/reports/payments?from=2026-01-01&to=2027-01-01'
curl -i 'http://127.0.0.1:8080/api/reports/repair-progress?limit=20'
```

В журнале совместимости: cache miss, затем cache hit; TTL 300 секунд. Контракт доступен на `/openapi.yaml`. Остановка сервера — `Ctrl+C`.

## Валидация и ошибки

Проверяются JSON-типы, обязательные положительные ID, приоритет 1–5, даты и период до 366 дней, limit 1–100. Неизвестные поля и неизвестные/повторные query-параметры отклоняются. Тело — один JSON-объект до 1 MiB с `Content-Type: application/json`.

Ошибки: `400` — ввод, `404` — объект/маршрут не найден, `405` — метод, `409` — бизнес-конфликт, `413` — размер тела, `415` — Content-Type, `500` — внутренняя ошибка, `503` — хранилище недоступно. Общий формат:

```json
{"error":{"code":"validation_error","message":"Некорректные входные данные","details":{"request_id":"Нужен положительный целый ID заявки"}}}
```

Закрытая/отменённая заявка, дубль задачи, сотрудник не мастер и пустая очередь отклоняются. Технические ошибки драйверов остаются в журнале. Тайм-аут HTTP-операции — 10 секунд.

## Проверки

Из `mongo_db`:

```bash
go test -run TestAPIValidation -v
API_INTEGRATION=1 go test -run '^TestAPIIntegration$' -v -count=1
```

Для интеграционного теста нужны **новая пустая SQL-база с миграциями**, отдельная база MongoDB и Redis с пустой очередью; подключения задаются теми же переменными окружения. Нужны также `python3`, `psql`, `mongosh`: тест использует общий генератор. Проверяются все шесть HTTP-операций, бизнес-ошибки, результаты отчётов и отказы. Данные остаются в учебных базах.

Настоящий отказ Redis, из `mongo_db` в дополнительном терминале:

```bash
docker compose -f ../infra/redis/compose.yaml stop redis
curl -i http://127.0.0.1:8080/api/reports/compatibility
curl -i http://127.0.0.1:8080/api/reports/queue-load
docker compose -f ../infra/redis/compose.yaml start redis
```

Ожидается: совместимость `200` из MongoDB, очередь `503`. Сырой результат проверки: [results/http_checks.txt](results/http_checks.txt).

## Границы реализации

- Локальный API без HTTP-аутентификации. ID сотрудника проверяется, личность пользователя — нет.
- Получение задачи сначала сохраняет активное назначение в `master_assignment` PostgreSQL, затем обновляет Redis. Приоритет 1 — высший. При одинаковом приоритете порядок определяется строковым ID. У очереди пока есть состояния `queued` и `claimed`.
- Между хранилищами нет общей транзакции. При недоступной MongoDB сводный отчёт возвращает `503`. Если после фиксации PostgreSQL задача осталась в очереди из-за ошибки Redis, следующий `claim` использует сохранённое назначение и согласует Redis. При потере ответа после обновления обоих хранилищ повтор может назначить следующую задачу. У операции пока нет ключа идемпотентности.
- В оплатах `from` включается, `to` — нет. Месяцы без оплат пропускаются; LAG и накопление ограничены выбранным периодом. Суммы — строки NUMERIC. Сводка ремонта берёт последние заявки по ID и считает все ревизии протоколов.
