# КТ-08 — Итоговая интеграция системы сервисного центра

Дата: 06.12.2026
Статус: предварительная версия до завершения интеграции.

## 1. Архитектура и владение данными

```mermaid
flowchart TD
    A[Приложение сервисного центра]
    A --> P[PostgreSQL]
    A --> M[MongoDB]
    A --> R[Redis]
    P -. Бизнес-идентификаторы .-> M
    M -. Отчёт совместимости .-> R
```

### PostgreSQL

Основной источник бизнес-данных.

| Таблицы | Ответственность |
|---|---|
| client, equipment | Клиенты и их оборудование |
| request | Заявки и текущие статусы |
| employee, master_assignment | Сотрудники и назначения |
| diagnosis | Основные результаты диагностики |
| work, repair | Работы и ремонты |
| part | Запчасти, цены и остатки |
| part_reservation, used_part | Резервирование и списание |
| payment | Оплата |
| status_history | История статусов |
| notification | Уведомления |

### MongoDB

Источник документных и технических данных.

| Коллекция | Ответственность |
|---|---|
| equipment_models | Характеристики моделей оборудования |
| parts_catalog | Атрибуты и совместимость запчастей |
| diagnostic_reports | Подробные отчёты диагностики |
| request_events | Расширенная история событий |

Связь с PostgreSQL осуществляется через pg_request_id,
pg_part_id, pg_diagnosis_id, pg_employee_id.

Существование внешних идентификаторов должно проверяться
интеграционным слоем приложения.

### Redis

Вспомогательное хранилище оперативных данных.

Реализован cache-aside отчёта совместимости:
- Тип данных: String, JSON.
- Ключ: db-study:<namespace>:<database>:compatibility-report:v1.
- TTL: 300 секунд.
- Источник: MongoDB.
- Инвалидация после изменения каталога.

Присутствие сотрудников в заявке описано как проектный
сценарий. TTL присутствия — 60 секунд.

Redis не является источником истины для заявок,
складских остатков и оплаты.

### Правила согласованности

1. При расхождении бизнес-данных приоритет имеет PostgreSQL.
2. Технические характеристики принадлежат MongoDB.
3. pg_snapshot в MongoDB является копией данных PostgreSQL.
4. Redis хранит производные и временные данные.
5. Кэш восстанавливается из постоянного источника.
6. Между хранилищами не предполагается общая ACID-транзакция.

## 2. Каталог будущих бизнес-событий

Каталог описывает предполагаемые контракты событий.
Наличие записи не означает реализацию брокера сообщений.

| Событие | Условие возникновения | Источник |
|---|---|---|
| request.created | Создана заявка | PostgreSQL |
| equipment.received | Принято оборудование | PostgreSQL |
| master.assigned | Назначен мастер | PostgreSQL |
| diagnosis.completed | Завершена диагностика | PostgreSQL |
| diagnostic_report.created | Сохранён подробный отчёт | MongoDB |
| repair.approved | Клиент согласовал ремонт | PostgreSQL |
| part.reserved | Зарезервирована запчасть | PostgreSQL |
| part.written_off | Списана запчасть | PostgreSQL |
| repair.completed | Завершён ремонт | PostgreSQL |
| request.status_changed | Изменён статус заявки | PostgreSQL |
| payment.completed | Зафиксирована оплата | PostgreSQL |
| request.closed | Закрыта заявка | PostgreSQL |
| catalog.updated | Изменён технический каталог | MongoDB |
| comment.added | Добавлен комментарий | MongoDB |

Предлагаемый формат события:

```json
{
  "event_id": "unique-event-id",
  "event_type": "request.status_changed",
  "schema_version": 1,
  "occurred_at": "2026-12-06T12:00:00Z",
  "aggregate_id": 42,
  "source": "postgresql",
  "payload": {
    "old_status": "Создана",
    "new_status": "Принята"
  }
}
```

Требования к будущей реализации:
- Публикация после успешного сохранения данных.
- Уникальный идентификатор события.
- Идемпотентная обработка повторной доставки.
- Версионирование формата.
- Отсутствие лишних персональных данных.

Для status_changed в MongoDB уже предусмотрен upsert
по уникальному pg_status_history_id.

Transactional outbox и брокер сообщений рассматриваются
как возможное дальнейшее развитие.

## 3. Сценарии отказов

| Отказ | Поведение системы | Восстановление |
|---|---|---|
| Redis недоступен | Отчёт читается из MongoDB | Повторное заполнение кэша |
| Ошибка записи в кэш | Отчёт возвращается пользователю | Следующий успешный запрос |
| Повреждённый JSON | Cache miss | Повторная агрегация |
| Ошибка инвалидации | Возможно устаревание кэша | TTL или ручная инвалидация |
| Перезапуск Redis | Восстановление AOF | Автоматически при запуске |
| MongoDB недоступна | Cache hit возможен; при miss команда завершится ошибкой | Восстановление MongoDB |
| PostgreSQL недоступен | Бизнес-операции должны возвращать контролируемую ошибку | Восстановление подключения |
| Повторная доставка статуса | Upsert по pg_status_history_id | Без создания дубликата |

Поведение HTTP API при отказах является требованием
к итоговой интеграции и требует отдельной проверки.

### Безопасность Redis

- Пользователь default отключён.
- Приложение работает от пользователя app.
- Доступ ограничен рабочими ключами и командами.
- Пароль хранится вне Git.
- Используется AOF с appendfsync everysec.
- Данные размещаются в постоянном Docker Volume.

При аварийном завершении возможна потеря последних
операций примерно за одну секунду.

## 4. Инструкция демонстрации

Все эксперименты выполняются в локальном тестовом окружении.

### 4.1. PostgreSQL

Из каталога Sprint2:

    make help
    make up
    make version
    python3 scripts/generate_data.py --help

Предварительно требуется запущенный PostgreSQL,
настроенный .env, psql и golang-migrate.

Параметры генератора выбираются согласно его справке.

### 4.2. MongoDB

При работающей MongoDB из Sprint2/mongo_db:

    go run .
    go run . demo
    go run . compatibility-report
    go run . compatibility-report-refresh
    go run . compatibility-report-saved

Для демонстрации непустого отчёта предварительно
заполнить тестовую базу service_center данными.

### 4.3. Redis: ACL и persistence

Из корня репозитория:

    cd Sprint2/infra/redis

При первом запуске:

    test -f users.acl || sed "s/CHANGE_ME/$(openssl rand -hex 24)/" users.acl.example > users.acl

Запуск и проверка:

    docker compose up -d
    ./test_persistence.sh

Ожидаемый результат: ALL TESTS PASSED.

Фактический результат от 06.12.2026:
8 из 8 проверок пройдены, TTL после перезапуска — 294 с.

### 4.4. Cache-aside

Из каталога Sprint2/infra/redis:

    export REDISCLI_AUTH="$(sed -n 's/^user app on >\([^ ]*\).*/\1/p' users.acl)"
    export REDIS_URL="redis://app:${REDISCLI_AUTH}@127.0.0.1:6379/0"
    export REDIS_CACHE_NAMESPACE=local
    cd ../../mongo_db

При работающей MongoDB:

    go run . compatibility-report-invalidate
    go run . compatibility-report
    go run . compatibility-report

Ожидается cache miss, затем cache hit.
Такой результат получен 06.12.2026 на пустом отчёте.

### 4.5. Отказ Redis

Из каталога Sprint2/mongo_db:

    docker compose -f ../infra/redis/compose.yaml stop redis
    go run . compatibility-report
    docker compose -f ../infra/redis/compose.yaml start redis

Ожидается обход кэша и чтение из MongoDB.
Проверено 06.12.2026 в 13:15:29: Redis остановлен, приложение зафиксировало connection refused и получило пустой отчёт из MongoDB. Redis успешно запущен обратно.

### 4.6. Аналитика и инфраструктурные эксперименты

Использовать существующие инструкции:

- Sprint2/mongo_db/docs/FACET_REPORT.md
- Sprint2/mongo_db/docs/PERFORMANCE.md
- Sprint2/mongo_db/docs/TRANSACTION_FAILURE.md
- Sprint2/mongo_db/sharding/README.md
- Sprint2/infra/postgres-replication/runbook.md

Репликацию и шардирование запускать отдельно
с учётом доступных ресурсов и занятых портов.

## 5. Статус итоговой интеграции

Подтверждено:
- SQL-миграции и структура PostgreSQL.
- Документная модель MongoDB.
- Аналитические отчёты MongoDB.
- Реализация cache-aside.
- ACL и AOF Redis.
- Восстановление Redis после штатного перезапуска.

Перед итоговой сдачей дополнить:
- Реализованный предметный сценарий Redis.
- Права ACL для его команд и ключей.
- Перечень бизнес-endpoints.
- OpenAPI и единый формат ошибок.
- Сквозные проверки HTTP API и отказов.
- Итоговые результаты производительности.

## 6. Источники

- README.md
- Sprint2/migrations/
- Sprint2/Makefile
- Sprint2/mongo_db/main.go
- Sprint2/mongo_db/report_cache.go
- Sprint2/mongo_db/docs/REDIS.md
- Sprint2/infra/redis/README.md
