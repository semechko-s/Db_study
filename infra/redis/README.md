# КТ-08 — ACL и persistence Redis

## Конфигурация

- Redis 7.4, Docker Compose.
- Пользователь приложения: app.
- Пользователь default отключён.
- Доступ ограничен ключами db-study:* и presence:*.
- Разрешены только необходимые команды.
- Persistence: AOF, appendfsync everysec.
- Данные сохраняются в Docker Volume.
- Пароль генерируется локально и не хранится в Git.

## Запуск

Выполнить из каталога infra/redis:

    sed "s/CHANGE_ME/$(openssl rand -hex 24)/" users.acl.example > users.acl
    docker compose up -d

Генерировать users.acl только при первом запуске.

## Автоматическая проверка

    ./test_persistence.sh

Тест предназначен для локального окружения,
так как выполняет перезапуск Redis.

## Результаты от 06.12.2026

- PASS: Authentication required
- PASS: Application authentication
- PASS: Allowed key
- PASS: Forbidden key
- PASS: Forbidden command
- PASS: Write persistent data
- PASS: AOF recovery
- PASS: TTL preserved (294 seconds)

Итог: 8/8, ALL TESTS PASSED.

Дополнительно проверено подключение Go-приложения:
cache miss при первом запросе, cache hit при повторном.
Проверка выполнена на пустом отчёте MongoDB.

## Обоснование AOF

AOF записывает изменяющие данные операции на диск.
Синхронизация everysec обеспечивает компромисс между
производительностью и надёжностью. При аварийном
отключении возможна потеря последних операций
примерно за одну секунду.

Redis не является основным источником бизнес-данных.
Кэш восстанавливается из MongoDB.

Права предметного сценария необходимо дополнительно
проверить после завершения его реализации.
