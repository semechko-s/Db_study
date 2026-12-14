# Стенд для экспериментов

Запускайте команды из `Sprint2/infra/experiments` с Docker Compose v2.
Стенд создаёт собственные контейнеры, сеть и тома. PostgreSQL, MongoDB и Redis
доступны внутри сети Compose. API доступен только на loopback. Пароли в
Compose предназначены для локального учебного стенда.
Стенд использует MongoDB 7.0 для совместимости с ядрами Linux, на которых
MongoDB 8.0.30 блокирует запуск ([SERVER-121912](https://jira.mongodb.org/browse/SERVER-121912)).

```bash
docker compose up -d --build api
docker compose ps -a
curl --fail http://127.0.0.1:18080/api/reports/compatibility
curl --fail http://127.0.0.1:18080/api/reports/queue-load
```

Перед запуском API `migrate` применяет SQL-миграции из `Sprint2/migrations`
через golang-migrate, а `mongo-indexes` создаёт индексы командой приложения.
Новый стенд начинает с пустых данных. При занятом порте задайте
`EXPERIMENTS_HTTP_PORT` и используйте тот же порт в HTTP-запросах.

## Сквозная проверка API из чистого окружения

Нужны доступ к Docker, Docker Compose v2, `python3` и `curl`. Из этого каталога выполните:

```bash
./test-clean-api.sh
```

Скрипт создаёт временный Compose-проект со свободным портом на loopback. Он применяет миграции, проверяет переходы заявки и откат ошибочных обновлений, загружает согласованные данные PostgreSQL и MongoDB, проверяет OpenAPI и все шесть HTTP-операций. Отдельно проверяются строка активного назначения в PostgreSQL, повтор после фиксации назначения без обновления Redis, ответы при остановке Redis и восстановление после запуска. При ошибке выводятся журналы. Контейнеры и тома временного проекта удаляются при выходе.

## Повторные замеры PostgreSQL

Из этого каталога используйте отдельный стенд без учебных данных:

```bash
docker compose -p service-center-pg-bench up -d migrate
docker compose -p service-center-pg-bench wait migrate
python3 ../../scripts/benchmark_postgres.py -- \
  docker compose -p service-center-pg-bench exec -T postgres psql -U lab -d service_center
docker compose -p service-center-pg-bench down
```

Скрипт проверяет наличие индексов миграции 004 и пустую базу. Фиксированный набор данных, прогревы и отключение индексов выполняются в одной транзакции. После прогона тестовые строки и изменения индексов откатываются. [Результаты и методика](../../reports/PERFORMANCE_AND_FAILURES.md#postgresql--активные-резервы)

## Профили нагрузки

Лёгкое заполнение PostgreSQL существующим генератором с фиксированным seed:

```bash
docker compose run --rm generate --mode development --seed 42
```

Нагрузочный профиль PostgreSQL запускает тот же генератор в режиме `load`,
включая 3 млн уведомлений по умолчанию. Первому запуску нужен доступ к PyPI.

```bash
docker compose --profile postgres-load run --rm generate
```

Генератор добавляет строки. Для сравнимых прогонов с одинаковым seed перед
каждым прогоном используйте пустую базу. Параметры объёма показывает команда
`docker compose run --rm generate --help`.

Профиль MongoDB запускает существующий бенчмарк индексов на отдельном экземпляре
MongoDB. Он создаёт по 120 тыс. документов в двух коллекциях и выводит JSON
с замерами до и после добавления индексов. Данные этого экземпляра хранятся
в памяти, пока контейнер работает.

```bash
docker compose --profile mongo-load run --rm --build mongo-benchmark
docker compose --profile mongo-load stop mongo-benchmark-db
```

Чтобы остановить стенд и сохранить данные:

```bash
docker compose --profile postgres-load --profile mongo-load down
```

Для полного сброса этого учебного проекта добавьте `--volumes` к команде
`down`. Это удалит данные стенда.

## Сценарий отказа Redis

На запущенном стенде выполните проверку, для которой нужны `curl` и `python3`:

```bash
./test-redis-outage.sh
```

Скрипт проверяет два отчёта до отказа, останавливает Redis и ожидает HTTP 503
с указанием Redis для отчёта очереди. Отчёт совместимости должен вернуться
с HTTP 200 и теми же данными из MongoDB. Затем скрипт запускает Redis и
проверяет восстановление обоих отчётов. При ошибке после начала остановки
обработчик выхода пытается запустить Redis. Во время проверки не меняйте
справочники MongoDB, поскольку скрипт сравнивает содержимое отчёта.
