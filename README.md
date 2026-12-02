# Экспресс-заказы

Заказ продуктов из магазина: покупатель смотрит каталог с остатками, собирает корзину и оформляет заказ, оператор ведёт заказ по статусам. Товар резервируется в момент оформления, поэтому два покупателя не могут купить последнюю пачку одновременно.

Итоговый проект курса «Разработка на Go» от X5 Tech. Внутри четыре сервиса на Go: шлюз, заказы, каталог и корзина.

## Быстрый старт

Нужен только Docker.

```bash
cp .env.example .env    # заменить JWT_SECRET и OPERATOR_PASSWORD
docker compose up -d --build --wait
```

Через минуту всё доступно на одном адресе:

- каталог: http://localhost:8080/api/v1/catalog/products
- Swagger UI: http://localhost:8080/swagger/index.html
- готовность: http://localhost:8080/ready

Compose поднимает PostgreSQL 18, тремя одноразовыми контейнерами применяет миграции трёх баз и запускает сервисы в порядке зависимостей. Остановка: `docker compose down`, вместе с данными `docker compose down -v`.

## Как устроено

```text
                       ┌──────────── gRPC ───────────▶ catalog ──▶ база catalog
клиент ──HTTP──▶ gateway ─────────── gRPC ───────────▶ cart ─────▶ база cart
                       └── HTTP ──▶ orders ──gRPC──▶ catalog, cart
                                      └──────────────▶ база orders
```

| Сервис | Что делает | Протокол | Данные |
|---|---|---|---|
| `gateway` | Единственная точка входа. Маршруты каталога и корзины переводит в gRPC-вызовы, остальное передаёт в `orders`. Проверяет токен для корзины | HTTP | нет |
| `orders` | Заказы, статусы, история, пользователи и токены. Оформляет заказ из корзины | HTTP, клиент gRPC | база `orders` |
| `catalog` | Товары, цены и остатки. Резервирует и возвращает товар | gRPC | база `catalog` |
| `cart` | Корзина покупателя | gRPC | база `cart` |

Почему разделено именно так:

- каталог читают постоянно, а меняют редко, и остаток должен меняться в одном месте, чтобы его нельзя было продать дважды;
- корзина пишется часто, живёт недолго и не требует истории;
- заказы требуют транзакций и аудита, их схема меняется вместе с правилами бизнеса;
- у каждого сервиса своя база и свои миграции, поэтому их можно менять и выкатывать по отдельности.

Сервис заказов работает и один, без каталога и корзины: шесть базовых маршрутов не зависят от соседей, а оформление из корзины в этом случае отвечает 503.

Контракты gRPC лежат в `api/proto`, код из них генерируется командой `make proto` в `internal/gen`.

## Сценарий покупки

```bash
B=http://localhost:8080

curl -s -X POST $B/api/v1/auth/register -H 'Content-Type: application/json' \
  -d '{"login":"anna","password":"correct-horse"}'
TOKEN=$(curl -s -X POST $B/api/v1/auth/login -H 'Content-Type: application/json' \
  -d '{"login":"anna","password":"correct-horse"}' | jq -r .access_token)

curl -s "$B/api/v1/catalog/products?limit=5"
curl -s -X PUT $B/api/v1/cart/items/1 -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"quantity":3}'
curl -s -X POST $B/api/v1/orders/checkout -H "Authorization: Bearer $TOKEN"
curl -s $B/api/v1/orders/1/history -H "Authorization: Bearer $TOKEN"
```

Что происходит при оформлении:

1. `orders` берёт корзину покупателя у `cart`.
2. `orders` просит `catalog` зарезервировать товары. Каталог уменьшает остатки одной транзакцией: либо все позиции, либо ни одной. Если товара не хватает, ответ 409 `OUT_OF_STOCK`, остатки не меняются.
3. `orders` создаёт заказ с названиями и ценами на момент резерва. Если заказ сохранить не удалось, резерв возвращается в каталог.
4. `orders` очищает корзину.

Когда оператор отменяет заказ, зарезервированный товар возвращается в остатки.

## API

Все маршруты доступны через шлюз на порту 8080. Подробности и примеры в Swagger UI.

| Метод | Путь | Что делает | Доступ |
|---|---|---|---|
| GET | `/health` | Процесс жив | все |
| GET | `/ready` | Сервис и всё, от чего он зависит, готовы | все |
| POST | `/api/v1/auth/register` | Регистрирует покупателя | все |
| POST | `/api/v1/auth/login` | Выдаёт токен | все |
| GET | `/api/v1/catalog/products` | Товары с ценами и остатками | все |
| GET | `/api/v1/cart` | Корзина с названиями, ценами и итогом | токен |
| PUT | `/api/v1/cart/items/{product_id}` | Кладёт товар или меняет количество | токен |
| DELETE | `/api/v1/cart/items/{product_id}` | Убирает товар | токен |
| DELETE | `/api/v1/cart` | Очищает корзину | токен |
| POST | `/api/v1/orders/checkout` | Оформляет заказ из корзины | токен |
| POST | `/api/v1/orders` | Создаёт заказ с позициями из запроса | токен |
| GET | `/api/v1/orders` | Список заказов | токен |
| GET | `/api/v1/orders/{id}` | Один заказ | токен |
| PATCH | `/api/v1/orders/{id}/status` | Меняет статус | оператор |
| GET | `/api/v1/orders/{id}/history` | История статусов | токен |

Шесть маршрутов из задания (`/health` и пять маршрутов `/api/v1/orders`) сохранили пути, формат JSON и коды ответов. Списки принимают `limit` (от 1 до 200, по умолчанию 50) и `offset`, список заказов ещё и `status`. Цена хранится целым числом в копейках.

## Повтор запросов

Клиент может потерять ответ на создание заказа и отправить запрос ещё раз. Чтобы не получить два заказа, `POST /api/v1/orders` и `POST /api/v1/orders/checkout` принимают заголовок `Idempotency-Key` длиной до 128 символов:

```bash
curl -s -X POST $B/api/v1/orders/checkout -H "Authorization: Bearer $TOKEN"   -H 'Idempotency-Key: 7c1e0c1e-pay-button'
```

Повтор с тем же ключом возвращает уже созданный заказ и не резервирует товар второй раз. Ключ действует в пределах одного покупателя. От гонки двух одинаковых запросов защищает уникальный индекс `(customer_id, idempotency_key)`: проигравший запрос возвращает свой резерв и отдаёт заказ победителя.

## Доступ

- Покупатель регистрируется сам, создаёт заказы и видит только свои. Чужой заказ для него не существует, ответ 404.
- Оператор видит все заказы и меняет статусы. Его учётная запись создаётся при старте из `OPERATOR_LOGIN` и `OPERATOR_PASSWORD`.
- Токен JWT подписан HS256 и живёт `JWT_TTL`. Проверяются подпись, алгоритм, издатель и срок.
- Без токена, с испорченным или просроченным токеном ответ 401. С исправным токеном, но без права на действие, ответ 403.
- Пароли хранятся только как bcrypt-хэши.

## Правила заказа

В заказе должна быть хотя бы одна позиция, у каждой непустое название, количество больше нуля и цена больше нуля. Итог считается как сумма `price × quantity`.

```text
new → processing → completed
new → cancelled
processing → cancelled
```

`completed` и `cancelled` конечные. Недопустимый переход отвечает 409.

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
| 400 | `VALIDATION_ERROR` | Данные не прошли проверку |
| 400 | `INVALID_STATUS` | Статус не из списка допустимых |
| 400 | `EMPTY_CART` | Оформление при пустой корзине |
| 401 | `UNAUTHORIZED` | Токена нет, он испорчен или просрочен |
| 401 | `INVALID_CREDENTIALS` | Неверный логин или пароль |
| 403 | `FORBIDDEN` | Действие не разрешено роли |
| 404 | `ORDER_NOT_FOUND` | Заказа нет или он чужой |
| 404 | `PRODUCT_NOT_FOUND` | Такого товара нет в каталоге |
| 409 | `INVALID_STATUS_TRANSITION` | Переход статуса запрещён |
| 409 | `CONCURRENT_UPDATE` | Заказ три раза подряд успевал изменить другой запрос |
| 409 | `OUT_OF_STOCK` | Товара на остатке меньше, чем в корзине |
| 409 | `PRODUCT_UNAVAILABLE` | Товар из корзины снят с продажи |
| 409 | `LOGIN_TAKEN` | Логин уже занят |
| 500 | `INTERNAL_ERROR` | Неожиданная ошибка, подробности только в логе |
| 503 | `NOT_READY` | Сервис или его зависимость не готовы, отдаёт только `/ready` |
| 503 | `SERVICE_UNAVAILABLE` | Сервис за шлюзом недоступен |
| 503 | `CHECKOUT_UNAVAILABLE` | Сервис заказов запущен без каталога и корзины |
| 504 | `TIMEOUT` | Запрос не уложился в `REQUEST_TIMEOUT` |

Тексты SQL-ошибок и стек клиенту не отдаются, они остаются в логе рядом с `request_id`.

## Базы данных

```text
orders:   users ◀── orders ◀── order_items
                       ▲
                       └────── order_status_history
catalog:  products
cart:     cart_items (user_id, product_id)
```

- Ограничения описаны в самой базе: допустимые статусы, положительные цена и количество, неотрицательный остаток, непустое название.
- Заказ, его позиции и первая запись истории сохраняются одной транзакцией. Смена статуса и запись в историю тоже одна транзакция.
- Колонка `orders.version` защищает от потерянного обновления: статус меняется запросом `UPDATE ... WHERE id = $1 AND version = $2`. Если строку успел изменить другой запрос, сервис перечитывает заказ и проверяет переход заново.
- Остаток уменьшается запросом `UPDATE products SET stock = stock - $2 WHERE id = $1 AND stock >= $2`, поэтому он не может уйти в минус при любом числе одновременных покупателей. Позиции резервируются в порядке идентификаторов, чтобы два оформления не заблокировали друг друга.
- Индексы: `orders (status, id)` для списка по статусу, `orders (customer_id, id)` для заказов покупателя, `order_status_history (order_id, id)` для истории.

Миграции лежат в `migrations/<сервис>` в формате goose, у каждой есть `Up` и `Down`. Они встроены в бинарник `migrate`:

```bash
go run ./cmd/migrate -service orders -up
go run ./cmd/migrate -service catalog -status
go run ./cmd/migrate -service cart -down
```

Повторный `-up` ничего не меняет: goose помнит применённые версии.

## Конфигурация

Всё читается из окружения, образец в `.env.example`. Настоящий `.env` в репозиторий не попадает.

| Переменная | По умолчанию | Кому нужна | Что задаёт |
|---|---|---|---|
| `JWT_SECRET` | обязательна | orders, gateway | Ключ подписи токенов, не короче 32 байт |
| `JWT_TTL` | `1h` | orders | Срок жизни токена |
| `OPERATOR_LOGIN`, `OPERATOR_PASSWORD` | пусто | orders | Оператор, которого сервис заводит при старте |
| `DATABASE_URL` | обязательна | orders, catalog, cart, migrate | Строка подключения к своей базе |
| `DB_MAX_CONNS`, `DB_MIN_CONNS` | `10`, `2` | orders, catalog, cart | Границы пула соединений |
| `DB_CONN_MAX_LIFETIME` | `30m` | orders, catalog, cart | Время жизни соединения |
| `HTTP_ADDR` | `:8080` | orders, gateway | Адрес HTTP-сервера |
| `GRPC_ADDR` | `:9090` | catalog, cart | Адрес gRPC-сервера |
| `CATALOG_GRPC_ADDR`, `CART_GRPC_ADDR` | пусто | orders, gateway | Адреса каталога и корзины |
| `ORDERS_URL` | обязательна | gateway | Адрес сервиса заказов |
| `REQUEST_TIMEOUT` | `5s` | orders, gateway | Дедлайн одного запроса |
| `SHUTDOWN_TIMEOUT` | `10s` | все | Сколько ждать активные запросы при остановке |
| `LOG_LEVEL` | `info` | все | debug, info, warn, error |

Если обязательной переменной нет или значение не разбирается, сервис не стартует и пишет, что именно не так.

## Логи и остановка

Логи пишутся в stdout в формате JSON через `log/slog`. На каждый HTTP-запрос и на каждый gRPC-вызов одна запись с методом, результатом, длительностью и `request_id`. Идентификатор берётся из заголовка `X-Request-ID` или создаётся шлюзом и передаётся дальше в каждый сервис, поэтому путь одного запроса находится во всех логах одной строкой поиска:

```bash
docker compose logs | grep 5f0c3a52-8d6f-4c1e-9d0b-6c1f5f6c2a11
```

По SIGINT или SIGTERM каждый сервис перестаёт принимать новые запросы, ждёт активные не дольше `SHUTDOWN_TIMEOUT`, закрывает пул соединений и пишет в лог, чем закончилась остановка:

```bash
docker compose stop orders && docker compose logs orders | tail -3
```

```json
{"level":"INFO","msg":"shutdown signal received, waiting for active requests"}
{"level":"INFO","msg":"HTTP server stopped, all active requests completed"}
{"level":"INFO","msg":"database connections closed"}
```

Паника в обработчике перехватывается, пишется в лог со стеком, клиент получает `INTERNAL_ERROR`, сервис продолжает работать.

## Контейнеры

- `Dockerfile` собирает все бинарники в два этапа. В итоговом образе `distroless` нет оболочки и пакетного менеджера, процессы работают не от root.
- У каждого сервиса есть healthcheck, который выполняет сам бинарник: `api -healthcheck`, `gateway -healthcheck`, `catalog -healthcheck`, `cart -healthcheck`.
- Порядок запуска задан условиями `depends_on`: база готова, миграции завершились успешно, каталог и корзина здоровы, затем заказы, затем шлюз.
- Наружу открыт только порт шлюза.

## Тесты

```bash
go test ./...                                   # модульные и API-тесты, база не нужна
make db-up && make test-integration             # интеграционные тесты на живом PostgreSQL
go test -race ./...                             # с детектором гонок
make lint                                       # golangci-lint и buf lint
```

| Группа | Где | Что проверяет |
|---|---|---|
| Модульные | `internal/order`, `service`, `catalog`, `cart`, `auth`, `config` | Правила заказа, переходы статусов, права доступа, оформление из корзины и возврат резерва, резерв остатков, корзина, токены, конфигурация |
| API | `internal/handler`, `internal/grpcserver` | Маршруты, JSON, коды ответов, 401 и 403, шлюз целиком поверх настоящих gRPC-серверов в памяти, коды ошибок gRPC |
| Интеграционные | `internal/repository/postgres` | SQL-хранилища трёх баз, транзакции и откат, конфликт версий, двадцать одновременных смен статуса, тридцать покупателей на десять единиц товара, миграции вниз и вверх |

Интеграционные тесты помечены тегом `integration` и берут адреса баз из `TEST_DATABASE_URL`, `TEST_CATALOG_DATABASE_URL` и `TEST_CART_DATABASE_URL`. Нужные базы создаёт `deploy/postgres/init.sql` при первом запуске PostgreSQL.

## Запуск из исходников

Нужны Go 1.27 или новее и Docker для базы.

```bash
docker compose up -d --wait postgres
export JWT_SECRET='любая строка не короче 32 байт'
export DATABASE_URL='postgres://orders:orders@localhost:5432/orders?sslmode=disable'
go run ./cmd/migrate -service orders -up
go run ./cmd/api
```

Так запускается один сервис заказов с шестью базовыми маршрутами. Каталог, корзина и шлюз запускаются так же из `cmd/catalog`, `cmd/cart` и `cmd/gateway` со своими переменными из таблицы выше.

## Структура репозитория

```text
api/proto/                      контракты gRPC
cmd/api/                        сервис заказов
cmd/catalog/, cmd/cart/         сервисы каталога и корзины
cmd/gateway/                    шлюз
cmd/migrate/                    применение миграций
internal/order/                 модель заказа, правила, ошибки
internal/service/               сценарии заказов и права доступа
internal/catalog/, internal/cart/   правила каталога и корзины
internal/auth/                  пользователи, пароли, токены
internal/handler/               HTTP: маршруты заказов и шлюза, ошибки, middleware
internal/grpcserver/            gRPC-серверы каталога и корзины, перехватчики
internal/grpcclient/            gRPC-клиенты для заказов и шлюза
internal/repository/postgres/   хранилища в PostgreSQL на pgx
internal/repository/memory/     хранилища в памяти для тестов
internal/httpserver/            запуск и остановка HTTP-сервера
internal/config/                конфигурация из окружения
internal/gen/                   код, сгенерированный из proto
migrations/                     SQL-миграции по сервисам
docs/                           сгенерированная Swagger-документация
deploy/                         файлы окружения
```

Запрос проходит слои в одну сторону: `handler` или `grpcserver` разбирает вход, `service` выполняет сценарий, `repository` работает с базой. `context.Context` идёт первым аргументом от входа до SQL-запроса и до gRPC-вызова соседнего сервиса, поэтому отмена запроса клиентом и дедлайн останавливают работу на любом слое.
