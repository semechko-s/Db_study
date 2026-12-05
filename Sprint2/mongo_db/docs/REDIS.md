# КТ-07-08 — модель Redis

Redis — вспомогательное хранилище, не источник истины. PostgreSQL хранит бизнес-данные, MongoDB — документы каталога и событий. Реализован кэш отчёта совместимости; присутствие ниже остаётся проектным сценарием.

| Сценарий | Ключ | Тип | TTL | Восстановление |
|---|---|---|---|---|
| Отчёт совместимости | `db-study:<namespace>:<database>:compatibility-report:v1` | String (JSON) | 300 с | Агрегация MongoDB по `equipment_models` и `parts_catalog` |
| Присутствие сотрудника в заявке | `presence:request:<request_id>:employee:<employee_id>` | String | 60 с | Новые heartbeat от авторизованных клиентов |

## Кэширование (cache-aside)

`compatibility-report` проверяет Redis до запуска агрегации. При hit он выводит кэшированный отчёт; при miss читает MongoDB и сохраняет JSON-массив строк (`manufacturer`, `model`, `part_count`) с TTL 300 с. Пустой отчёт хранится как `[]`. Ошибки MongoDB не кэшируются и завершают команду с ненулевым кодом без частичного отчёта. Невалидный JSON считается промахом. При ошибке GET отчёт читается напрямую из MongoDB; ошибка SET не мешает вернуть отчёт. Таймаут Redis — 250 мс на операцию. `compatibility-report-saved` не использует этот кэш.

После успешной записи в `equipment_models` или `parts_catalog` через `Create`, `Update`, `Delete` приложение выполняет `DEL`. Ошибка `DEL` логируется, но не делает успешную запись неуспешной. После прямых записей в MongoDB выполните `compatibility-report-invalidate` с теми же настройками Redis. При сбое инвалидации или при гонке агрегации с записью кэш может быть устаревшим до истечения TTL сохранённой копии. Для строго актуального чтения запускайте отчёт без `REDIS_URL`.

Проверка из каталога `Sprint2/mongo_db` при работающих MongoDB и Redis:

```bash
docker run -d --name db-study-redis -p 127.0.0.1:6379:6379 redis:7
docker exec db-study-redis redis-cli PING
export REDIS_URL=redis://127.0.0.1:6379/0
export REDIS_CACHE_NAMESPACE=local
go run . compatibility-report-invalidate
go run . compatibility-report  # miss
go run . compatibility-report  # hit
redis-cli TTL db-study:local:service_center:compatibility-report:v1
go run . compatibility-report-invalidate
go run . compatibility-report  # miss
REDIS_URL=redis://127.0.0.1:1/0 go run . compatibility-report  # bypass → MongoDB
```

При использовании общего Redis задайте уникальный `REDIS_CACHE_NAMESPACE` для каждого источника MongoDB и одинаковый namespace для читателей и писателей одного источника. Без `REDIS_URL` кэш отключён.

## Предметный сценарий: присутствие в заявке

После проверки прав доступа приложение каждые 20 секунд выполняет `SET presence:request:42:employee:10 active EX 60`. Для отображения присутствия проверять ключи известных сотрудников через MGET; при необходимости обнаружения ключей использовать SCAN с MATCH, не KEYS. При прекращении heartbeat ключ исчезнет не позднее 60 секунд после последнего сигнала. Для нескольких вкладок одного сотрудника не удалять общий ключ при закрытии одной вкладки. После перезапуска Redis активные клиенты восстановят присутствие очередным heartbeat. При сбое Redis показывать статус «неизвестно». Это информационный индикатор, не блокировка и не доказательство фактической работы. Идентификаторы заявки и сотрудника относятся к PostgreSQL.

Пример команд (условные идентификаторы):

```redis
SET presence:request:42:employee:10 active EX 60
GET presence:request:42:employee:10
TTL presence:request:42:employee:10
```
