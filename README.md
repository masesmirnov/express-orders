# Сервис заказов

Backend-сервис заказов на Go и PostgreSQL. Создаёт заказ, отдаёт один заказ и список, меняет статус по разрешённым переходам и хранит историю статусов. Итоговый проект курса «Разработка на Go» от X5 Tech.

## Быстрый старт

Нужны Go 1.27 или новее и Docker.

```bash
cp .env.example .env
make db-up          # PostgreSQL 18 в Docker и база для тестов
make migrate-up     # схема базы
make run            # сервис на :8080
```

После запуска:

- проверка, что процесс жив: http://localhost:8080/health
- проверка, что база доступна: http://localhost:8080/ready
- Swagger UI: http://localhost:8080/swagger/index.html

`make` читает адрес базы из переменной `DATABASE_URL`, по умолчанию это база из `docker-compose.yml`. Без `make` то же самое делается так:

```bash
docker compose up -d --wait postgres
export DATABASE_URL='postgres://orders:orders@localhost:5432/orders?sslmode=disable'
go run ./cmd/migrate -up
go run ./cmd/api
```

## Переменные окружения

Вся конфигурация читается из окружения, образец лежит в `.env.example`. Настоящий `.env` в репозиторий не попадает.

| Переменная | По умолчанию | Что задаёт |
|---|---|---|
| `DATABASE_URL` | обязательна | Строка подключения к PostgreSQL |
| `HTTP_ADDR` | `:8080` | Адрес HTTP-сервера |
| `DB_MAX_CONNS` | `10` | Верхняя граница пула соединений |
| `DB_MIN_CONNS` | `2` | Сколько соединений держать открытыми |
| `DB_CONN_MAX_LIFETIME` | `30m` | Время жизни одного соединения |
| `REQUEST_TIMEOUT` | `5s` | Дедлайн обработки одного запроса |
| `SHUTDOWN_TIMEOUT` | `10s` | Сколько ждать активные запросы при остановке |
| `LOG_LEVEL` | `info` | Уровень логов: debug, info, warn, error |

Если обязательной переменной нет или значение не разбирается, сервис не стартует и пишет, что именно не так.

## API

| Метод | Путь | Что делает | Успех |
|---|---|---|---:|
| GET | `/health` | Процесс жив | 200 |
| GET | `/ready` | База доступна | 200 |
| POST | `/api/v1/orders` | Создаёт заказ | 201 |
| GET | `/api/v1/orders` | Список заказов в порядке создания | 200 |
| GET | `/api/v1/orders/{id}` | Один заказ | 200 |
| PATCH | `/api/v1/orders/{id}/status` | Меняет статус | 200 |
| GET | `/api/v1/orders/{id}/history` | История статусов | 200 |

Список принимает необязательные параметры `limit` (от 1 до 200, по умолчанию 50), `offset` и `status`.

```bash
curl -s -X POST localhost:8080/api/v1/orders \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":1,"price":500000}]}'

curl -s -X PATCH localhost:8080/api/v1/orders/1/status \
  -H 'Content-Type: application/json' \
  -d '{"status":"processing"}'

curl -s localhost:8080/api/v1/orders/1/history
curl -s 'localhost:8080/api/v1/orders?status=processing&limit=20'
```

```json
{
  "id": 1,
  "items": [{"name": "Keyboard", "quantity": 1, "price": 500000}],
  "total_price": 500000,
  "status": "new",
  "created_at": "2026-12-03T10:15:00Z"
}
```

Цена хранится целым числом в копейках. Итог считается как сумма `price × quantity` по всем позициям.

## Правила

При создании заказа проверяется, что в нём есть хотя бы одна позиция, у каждой позиции непустое название, количество больше нуля и цена больше нуля.

Новый заказ получает статус `new`. Разрешены только такие переходы:

```text
new → processing → completed
new → cancelled
processing → cancelled
```

`completed` и `cancelled` конечные, из них выйти нельзя.

## Ошибки

Любая ошибка приходит в одном формате:

```json
{
  "error": "status transition is not allowed: from completed to processing",
  "code": "INVALID_STATUS_TRANSITION"
}
```

| HTTP | code | Когда |
|---:|---|---|
| 400 | `INVALID_JSON` | Тело запроса не разбирается как JSON |
| 400 | `INVALID_ID` | Идентификатор в пути не положительное целое число |
| 400 | `INVALID_QUERY` | Некорректные `limit` или `offset` |
| 400 | `VALIDATION_ERROR` | Заказ не прошёл проверку позиций |
| 400 | `INVALID_STATUS` | Статус не из списка допустимых |
| 404 | `ORDER_NOT_FOUND` | Заказа с таким идентификатором нет |
| 409 | `INVALID_STATUS_TRANSITION` | Переход статуса запрещён |
| 409 | `CONCURRENT_UPDATE` | Заказ три раза подряд успевал изменить другой запрос |
| 500 | `INTERNAL_ERROR` | Неожиданная ошибка, подробности только в логе |
| 503 | `NOT_READY` | База недоступна, отдаёт только `/ready` |
| 504 | `TIMEOUT` | Запрос не уложился в `REQUEST_TIMEOUT` |

Тексты SQL-ошибок и стек клиенту не отдаются, они остаются в логе рядом с `request_id`.

## База данных

```text
orders                    order_items                order_status_history
  id          PK            id        PK               id         PK
  status                    order_id  FK → orders      order_id   FK → orders
  total_price               position                   status
  version                   name                       changed_at
  created_at                quantity
                            price
```

- Ограничения описаны в самой базе: допустимые статусы, положительные цена и количество, непустое название, уникальная пара `(order_id, position)`.
- Индекс `(status, id)` обслуживает список с фильтром по статусу, индекс `(order_id, id)` отдаёт историю в порядке записи.
- Заказ, его позиции и первая запись истории сохраняются одной транзакцией. Смена статуса и запись в историю тоже одна транзакция.
- Колонка `version` защищает от потерянного обновления. Статус меняется запросом `UPDATE ... WHERE id = $1 AND version = $2`. Если строку успел изменить другой запрос, сервис перечитывает заказ и проверяет переход заново.

Миграции лежат в `migrations/` в формате goose, у каждой есть `Up` и `Down`. Они встроены в бинарник `cmd/migrate`:

```bash
make migrate-up        # применить все новые
make migrate-status    # что применено
make migrate-down      # откатить последнюю
```

Повторный `migrate-up` ничего не меняет: goose помнит применённые версии в своей таблице.

## Остановка

По SIGINT или SIGTERM сервис перестаёт принимать новые соединения, ждёт активные запросы не дольше `SHUTDOWN_TIMEOUT`, закрывает пул соединений с базой и пишет в лог, чем закончилась остановка.

## Логи

Логи пишутся в stdout в формате JSON через `log/slog`. На каждый запрос одна запись:

```json
{"time":"2026-12-03T10:15:00Z","level":"INFO","msg":"request completed","method":"POST","path":"/api/v1/orders","status":201,"duration":"3.1ms","request_id":"5f0c3a52-8d6f-4c1e-9d0b-6c1f5f6c2a11"}
```

`request_id` берётся из заголовка `X-Request-ID` или создаётся сервисом и возвращается в том же заголовке ответа. Паника в обработчике перехватывается, пишется в лог вместе со стеком, клиент получает `INTERNAL_ERROR`, сервер продолжает работать.

## Тесты

```bash
make test               # модульные и API-тесты, база не нужна
make test-integration   # интеграционные тесты на живом PostgreSQL
make race               # то же, что test, с детектором гонок
make cover              # покрытие
make lint               # golangci-lint
```

| Группа | Где | Что проверяет |
|---|---|---|
| Модульные | `internal/order`, `internal/service`, `internal/config` | Проверка позиций, подсчёт итога, переходы статусов, повтор после конфликта версий, разбор конфигурации |
| API | `internal/handler` | Маршруты, JSON, коды ответов, формат ошибок, лог запроса, восстановление после паники, таймаут |
| Интеграционные | `internal/repository/postgres` | SQL-репозиторий, транзакции и откат, конфликт версий, двадцать одновременных смен статуса, миграции вниз и вверх, полный сценарий через HTTP |

Интеграционные тесты помечены тегом `integration` и берут адрес базы из `TEST_DATABASE_URL`. `make db-up` создаёт для них отдельную базу `orders_test`.

## Устройство

```text
HTTP-запрос → handler → service → repository → PostgreSQL
```

```text
cmd/api/                        сборка зависимостей, запуск и остановка сервера
cmd/migrate/                    применение миграций
internal/config/                конфигурация из окружения
internal/order/                 модель заказа, правила, ошибки, интерфейс хранилища
internal/service/               сценарии: создать, получить, сменить статус, история
internal/repository/postgres/   хранилище в PostgreSQL на pgx
internal/repository/memory/     хранилище в памяти для тестов
internal/handler/               маршруты, разбор запросов, ошибки, middleware
migrations/                     SQL-миграции
docs/                           сгенерированная Swagger-документация
```

- `handler` читает запрос, проверяет его формат, вызывает сервис и превращает результат или ошибку в HTTP-ответ. Про бизнес-правила он не знает.
- `service` собирает сценарии и ничего не знает про HTTP и про то, где лежат данные.
- Правила самого заказа лежат в пакете `order` рядом с данными, чтобы их нельзя было обойти.
- `repository` описан интерфейсом, потому что реализаций две: PostgreSQL в работе и память в тестах.
- `context.Context` идёт первым аргументом от обработчика до SQL-запроса, поэтому отмена запроса клиентом и дедлайн останавливают работу на любом слое.
