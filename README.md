# Сервис заказов

Backend-сервис заказов на Go и PostgreSQL. Создаёт заказ, отдаёт один заказ и список, меняет статус по разрешённым переходам и хранит историю статусов. Доступ к заказам закрыт JWT-токенами. Итоговый проект курса «Разработка на Go» от X5 Tech.

## Быстрый старт в Docker

Нужен только Docker.

```bash
cp .env.example .env    # и заменить в нём JWT_SECRET и OPERATOR_PASSWORD
docker compose up -d --build --wait
```

Compose поднимает PostgreSQL 18, дожидается его готовности, одноразовым контейнером применяет миграции и только после этого запускает сервис. Остановка: `docker compose down`, вместе с данными `docker compose down -v`.

## Запуск из исходников

Нужны Go 1.27 или новее и Docker для базы.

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
export JWT_SECRET='любая строка не короче 32 байт'
go run ./cmd/migrate -up
go run ./cmd/api
```

## Переменные окружения

Вся конфигурация читается из окружения, образец лежит в `.env.example`. Настоящий `.env` в репозиторий не попадает.

| Переменная | По умолчанию | Что задаёт |
|---|---|---|
| `DATABASE_URL` | обязательна | Строка подключения к PostgreSQL |
| `JWT_SECRET` | обязательна | Ключ подписи токенов, не короче 32 байт |
| `JWT_TTL` | `1h` | Срок жизни токена |
| `OPERATOR_LOGIN` | пусто | Логин оператора, которого сервис заводит при старте |
| `OPERATOR_PASSWORD` | пусто | Пароль оператора, обязателен вместе с логином |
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
| POST | `/api/v1/auth/register` | Регистрирует покупателя | 201 |
| POST | `/api/v1/auth/login` | Выдаёт токен | 200 |
| POST | `/api/v1/orders` | Создаёт заказ | 201 |
| GET | `/api/v1/orders` | Список заказов в порядке создания | 200 |
| GET | `/api/v1/orders/{id}` | Один заказ | 200 |
| PATCH | `/api/v1/orders/{id}/status` | Меняет статус | 200 |
| GET | `/api/v1/orders/{id}/history` | История статусов | 200 |

Список принимает необязательные параметры `limit` (от 1 до 200, по умолчанию 50), `offset` и `status`. Все маршруты `/api/v1/orders` требуют заголовок `Authorization: Bearer <токен>`.

```bash
curl -s -X POST localhost:8080/api/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"login":"anna","password":"correct-horse"}'

TOKEN=$(curl -s -X POST localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"login":"anna","password":"correct-horse"}' | jq -r .access_token)

curl -s -X POST localhost:8080/api/v1/orders \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":1,"price":500000}]}'

curl -s localhost:8080/api/v1/orders/1/history -H "Authorization: Bearer $TOKEN"
curl -s 'localhost:8080/api/v1/orders?status=new&limit=20' -H "Authorization: Bearer $TOKEN"
```

Статус меняет оператор, его токен получают тем же `/api/v1/auth/login` с логином и паролем из `OPERATOR_LOGIN` и `OPERATOR_PASSWORD`:

```bash
curl -s -X PATCH localhost:8080/api/v1/orders/1/status \
  -H "Authorization: Bearer $OPERATOR_TOKEN" -H 'Content-Type: application/json' \
  -d '{"status":"processing"}'
```

```json
{
  "id": 1,
  "customer_id": 1,
  "items": [{"name": "Keyboard", "quantity": 1, "price": 500000}],
  "total_price": 500000,
  "status": "new",
  "created_at": "2026-12-03T10:15:00Z"
}
```

Цена хранится целым числом в копейках. Итог считается как сумма `price × quantity` по всем позициям.

## Доступ

- Покупатель регистрируется сам, создаёт заказы и видит только свои. Чужой заказ для него не существует, сервис отвечает 404.
- Оператор видит все заказы и меняет статусы. Его учётная запись создаётся при старте из переменных окружения.
- Токен подписан HS256 и живёт `JWT_TTL`. Сервис проверяет подпись, алгоритм, издателя и срок действия.
- Без токена, с испорченным или просроченным токеном ответ 401. С исправным токеном, но без права на действие, ответ 403.
- Пароли хранятся только как bcrypt-хэши.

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
| 400 | `VALIDATION_ERROR` | Логин или пароль не подходят по длине |
| 401 | `UNAUTHORIZED` | Токена нет, он испорчен или просрочен |
| 401 | `INVALID_CREDENTIALS` | Неверный логин или пароль |
| 403 | `FORBIDDEN` | Действие не разрешено роли, например покупатель меняет статус |
| 404 | `ORDER_NOT_FOUND` | Заказа с таким идентификатором нет или он чужой |
| 409 | `LOGIN_TAKEN` | Логин уже занят |
| 409 | `INVALID_STATUS_TRANSITION` | Переход статуса запрещён |
| 409 | `CONCURRENT_UPDATE` | Заказ три раза подряд успевал изменить другой запрос |
| 500 | `INTERNAL_ERROR` | Неожиданная ошибка, подробности только в логе |
| 503 | `NOT_READY` | База недоступна, отдаёт только `/ready` |
| 504 | `TIMEOUT` | Запрос не уложился в `REQUEST_TIMEOUT` |

Тексты SQL-ошибок и стек клиенту не отдаются, они остаются в логе рядом с `request_id`.

## База данных

```text
users                  orders                     order_items               order_status_history
  id             PK      id           PK            id        PK              id         PK
  login      UNIQUE      customer_id  FK → users    order_id  FK → orders     order_id   FK → orders
  password_hash          status                     position                  status
  role                   total_price                name                      changed_at
  created_at             version                    quantity
                         created_at                 price
```

- Ограничения описаны в самой базе: допустимые статусы, положительные цена и количество, непустое название, уникальная пара `(order_id, position)`.
- Индекс `(status, id)` обслуживает список с фильтром по статусу, `(customer_id, id)` список заказов покупателя, `(order_id, id)` отдаёт историю в порядке записи.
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

```bash
docker compose stop api
docker compose logs api | tail -3
```

```json
{"level":"INFO","msg":"shutdown signal received, waiting for active requests"}
{"level":"INFO","msg":"HTTP server stopped, all active requests completed"}
{"level":"INFO","msg":"database connections closed"}
```

## Контейнеры

- `Dockerfile` собирает сервис и мигратор в два этапа. В итоговом образе `distroless` нет оболочки и пакетного менеджера, процесс работает не от root.
- В Compose у базы и у сервиса есть healthcheck. Сервис проверяет себя сам: `api -healthcheck` обращается к `/ready`.
- Порядок запуска задан условиями `depends_on`: база готова, затем миграции завершились успешно, затем сервис.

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
| Модульные | `internal/order`, `internal/service`, `internal/auth`, `internal/config` | Проверка позиций, подсчёт итога, переходы статусов, правила доступа, повтор после конфликта версий, выпуск и проверка токенов, разбор конфигурации |
| API | `internal/handler` | Маршруты, JSON, коды ответов, формат ошибок, 401 и 403, лог запроса, восстановление после паники, таймаут |
| Интеграционные | `internal/repository/postgres` | SQL-репозитории, транзакции и откат, конфликт версий, двадцать одновременных смен статуса, миграции вниз и вверх, полный сценарий через HTTP с регистрацией и токенами |

Интеграционные тесты помечены тегом `integration` и берут адрес базы из `TEST_DATABASE_URL`. `make db-up` создаёт для них отдельную базу `orders_test`.

## Устройство

```text
HTTP-запрос → handler → service → repository → PostgreSQL
```

```text
cmd/api/                        сборка зависимостей, запуск и остановка сервера
cmd/migrate/                    применение миграций
internal/config/                конфигурация из окружения
internal/auth/                  пользователи, пароли, выпуск и проверка JWT
internal/order/                 модель заказа, правила, ошибки, интерфейс хранилища
internal/service/               сценарии: создать, получить, сменить статус, история
internal/repository/postgres/   хранилище в PostgreSQL на pgx
internal/repository/memory/     хранилище в памяти для тестов
internal/handler/               маршруты, разбор запросов, ошибки, middleware
migrations/                     SQL-миграции
docs/                           сгенерированная Swagger-документация
```

- `handler` читает запрос, проверяет его формат, вызывает сервис и превращает результат или ошибку в HTTP-ответ. Про бизнес-правила он не знает.
- `service` собирает сценарии, решает, кому что можно, и ничего не знает про HTTP и про то, где лежат данные.
- Правила самого заказа лежат в пакете `order` рядом с данными, чтобы их нельзя было обойти.
- `repository` описан интерфейсом, потому что реализаций две: PostgreSQL в работе и память в тестах.
- `context.Context` идёт первым аргументом от обработчика до SQL-запроса, поэтому отмена запроса клиентом и дедлайн останавливают работу на любом слое.
