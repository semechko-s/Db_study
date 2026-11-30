# MongoDB Sharding — Спринт 7

## Цель

Сравнение кандидатов на ключ шардирования, распределение крупной коллекции между двумя шардами и исследование различий между targeted query и scatter-gather query.

## Предметная область

Система сервисного центра и обработки заявок.

Экспериментальная коллекция: `service_center.request_events_shard_lab`.

Количество документов: 120 000.

Выбранный ключ шардирования:

```javascript
{ pg_request_id: "hashed" }
```

## Структура проекта

| Файл или каталог | Назначение |
|---|---|
| `compose.yaml` | Конфигурация шардированного кластера MongoDB |
| `.env.example` | Шаблон переменных окружения |
| `scripts/` | Скрипты инициализации и проведения эксперимента |
| `artifacts/` | Результаты экспериментальных измерений |
| `shard_key_comparison.md` | Сравнение кандидатов на ключ шардирования |
| `sharding_experiment.md` | Журнал эксперимента |

## Подготовка окружения

Все команды выполняются из каталога `Sprint2/mongo_db/sharding`.

### 1. Настройка переменных окружения

```bash
cp .env.example .env
```

Необходимо заменить значения паролей в файле `.env`.

### 2. Создание ключа внутренней аутентификации MongoDB

```bash
mkdir -p secrets
openssl rand -base64 756 > secrets/mongo-keyfile
chmod 400 secrets/mongo-keyfile
```

### 3. Запуск кластера

```bash
docker compose --env-file .env up -d
```

Проверка состояния контейнеров:

```bash
docker compose --env-file .env ps -a
```

### 4. Запуск вспомогательного контейнера

```bash
docker compose --env-file .env --profile tools up -d client
```

## Учебный эксперимент на Go

После успешного завершения `cluster-init` запусти из этого каталога:

```bash
set -a
source .env
set +a
go run ./lab
```

Скрипт создаёт учебную коллекцию `request_events_go_lab`. [Результаты запуска](artifacts/go-sharding-lab.txt).

## Проведение эксперимента

### 1. Проверка состояния кластера

```bash
docker compose --env-file .env exec client \
  sh /scripts/root-client.sh /scripts/cluster-status.js
```

### 2. Генерация экспериментальных данных

На новом кластере с пустой экспериментальной коллекцией выполнить:

```bash
docker compose --env-file .env exec client \
  sh /scripts/app-client.sh /scripts/seed-data.js
```

Генератор создаёт синтетические документы со следующими характеристиками:

- 120 000 документов;
- 5 000 уникальных идентификаторов заявок;
- 24 события на одну заявку;
- 1 000 уникальных идентификаторов сотрудников;
- тип события `comment_added`.

Генератор предназначен для воспроизведения эксперимента на новой пустой коллекции. Не следует запускать его поверх исходного экспериментального набора, перенесённого с помощью mongorestore, поскольку полное совпадение документов двух наборов не проверялось.

### 3. Проверка распределения документов

```bash
docker compose --env-file .env exec client \
  sh /scripts/root-client.sh /scripts/distribution.js
```

### 4. Сравнение маршрутизации запросов

```bash
docker compose --env-file .env exec client \
  sh /scripts/app-client.sh /scripts/routing-comparison.js
```

### 5. Повторные измерения

```bash
mkdir -p artifacts

for i in 1 2 3 4 5; do
  echo "=== Run $i ==="
  docker compose --env-file .env exec -T client \
    sh /scripts/app-client.sh /scripts/routing-comparison.js
done | tee artifacts/routing-comparison-reproduced.txt
```

## Сравнение ranged и hashed

Дополнительный эксперимент создаёт две коллекции с одинаковыми 120 000 событиями и ключами `{ pg_request_id: 1 }` и `{ pg_request_id: "hashed" }`. Сравниваются распределение документов и маршрутизация одинаковых точечных и диапазонных запросов.

Код, команды запуска, результаты и ограничения приведены в (ranged_vs_hashed.md). Все измерения сохраняются в (artifacts/ranged-vs-hashed.json).

## Результаты эксперимента

В ходе первоначального эксперимента использовался набор из 120 000 синтетических документов, перенесённый с помощью `mongodump` и `mongorestore`.

Распределение документов:

| Шард | Количество документов | Доля |
|---|---:|---:|
| shard1 | 60 600 | 50,5% |
| shard2 | 59 400 | 49,5% |

Запрос с условием равенства по полю `pg_request_id` направляется на один шард. Запрос по полю `type` направляется на оба шарда.

Подробные результаты представлены в файлах `shard_key_comparison.md`, `sharding_experiment.md` и каталоге `artifacts`.

Для воспроизведения эксперимента подготовлен скрипт `seed-data.js`. Его работоспособность проверена на отдельной шардированной коллекции с 10 000 документов и включённой валидацией. Фактическое распределение данных и время выполнения запросов при повторном развёртывании могут отличаться.

## Остановка кластера

```bash
docker compose --env-file .env --profile tools down
```

При остановке кластера данные сохраняются в Docker volumes.

## Безопасность

Файл `.env` и каталог `secrets/` содержат данные для аутентификации и не должны добавляться в Git.