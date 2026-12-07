# TripGo Trip Service

## Переменные окружения

Переменные в таблице ниже обязательны. Сервис завершает запуск с ошибкой, если переменная отсутствует или имеет неверный формат. Настройки OpenTelemetry перечислены отдельно.

| Переменная | Назначение | Пример |
|---|---|---|
| `HTTP_ADDR` | Адрес HTTP-сервера | `:8080` |
| `HTTP_READ_TIMEOUT` | Максимальное время чтения всего HTTP-запроса | `5s` |
| `HTTP_READ_HEADER_TIMEOUT` | Максимальное время чтения заголовков | `2s` |
| `HTTP_WRITE_TIMEOUT` | Максимальное время отправки ответа | `10s` |
| `HTTP_IDLE_TIMEOUT` | Максимальное время ожидания следующего запроса keep-alive | `60s` |
| `LOG_LEVEL` | Уровень логирования | `info` |
| `SHUTDOWN_TIMEOUT` | Общий лимит на завершение сервиса | `10s` |
| `DATABASE_URL` | Строка подключения PostgreSQL | `postgres://user:pass@localhost:5432/tripgo?sslmode=disable` |
| `DATABASE_MAX_CONNS` | Максимум соединений в пуле | `10` |
| `DATABASE_MIN_CONNS` | Минимум соединений в пуле | `2` |
| `DATABASE_MAX_CONN_LIFETIME` | Максимальное время жизни соединения | `30m` |
| `DATABASE_CONNECT_TIMEOUT` | Таймаут проверки подключения при старте | `5s` |
| `DATABASE_QUERY_TIMEOUT` | Таймаут запросов к PostgreSQL | `3s` |
| `IDEMPOTENCY_KEY_RETENTION` | Срок хранения ключей идемпотентности | `24h` |

| Переменная | Значение |
|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `из `.env` после запуска окружения |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` |
| `OTEL_TRACES_SAMPLER` | `parentbased_always_on` |
| `OTEL_METRIC_EXPORT_INTERVAL` | `1000` мс для локальной проверки |
| `OTEL_BSP_SCHEDULE_DELAY` | `1000` мс для локальной проверки |

## Миграции и запуск

Из корня проекта:

```bash
tripgoctl environment start
tripgoctl connect
make migrate
make run
```

Сервис слушает адреса из `HTTP_ADDR` и `GRPC_ADDR`. PostgreSQL, OpenTelemetry, Push Service и Kafka подключаются по значениям из сгенерированного `.env`. Для миграций доступны также `make migrate-status` и `make migrate-down`. Все изменения схемы выполняются Goose-миграциями из `migrations/`.

При `SIGINT` или `SIGTERM` HTTP и gRPC завершают активные запросы,
consumer перестаёт читать новые записи и коммитит обработанные, а воркеры
заканчивают работу в пределах `SHUTDOWN_TIMEOUT`.

## Реализовано

| Метод и путь | Поведение |
|---|---|
| `POST /api/v1/trips` | Создаёт активную поездку и запись истории статуса. Возвращает `201` и `Location`. Если у водителя уже есть активная поездка, возвращает `409` с кодом `driver_busy`. При повторе с тем же `Idempotency-Key` и телом в течение `IDEMPOTENCY_KEY_RETENTION` возвращает сохранённый ответ с `200`; тот же ключ с другим телом даёт `409 idempotency_conflict`. По истечении срока ключ можно использовать повторно. |
| `GET /api/v1/trips/{tripId}` | Возвращает поездку; отвечает `400` для некорректного UUID и `404`, если поездка не найдена. |
| `POST /api/v1/trips/{tripId}/finish` | Завершает активную поездку и записывает переход статуса в той же транзакции. Повторное завершение возвращает `409`, неизвестный ID — `404`. |
| `POST /api/v1/trips/{tripId}/positions` | Сохраняет точку активной поездки и обновляет время последней координаты. Возвращает `201`, ошибки валидации — `400`, неизвестная поездка — `404`, завершённая — `409`. |
| `GET /api/v1/trips/{tripId}/positions` | Возвращает все точки маршрута, включая пустой список для поездки без точек. Сортировка по `recorded_at`, затем по `id`. |
| `GET /health` | Проверка liveness процесса. |
| `GET /ready` | Проверяет подключение к PostgreSQL; возвращает `503`, если база недоступна. |

### Основные решения

- Поездка и запись истории её статуса создаются в одной транзакции.
- Пул PostgreSQL создаётся с ограничениями `DATABASE_MAX_CONNS`, `DATABASE_MIN_CONNS` и `DATABASE_MAX_CONN_LIFETIME`; настройки HTTP-таймаутов берутся из `.env`.
- Частичный уникальный индекс `trips_one_active_trip_per_driver_idx` не допускает две активные поездки одного водителя, в том числе при параллельных запросах. Нарушение индекса при `INSERT` переводится в `ErrDriverBusy` и HTTP `409`; отдельной предварительной проверки нет.
- Middleware идемпотентности резервирует ключ, выполняет создание поездки и сохраняет ответ в одной транзакции. Для сравнения запросов хранятся SHA-256 и каноническое тело; совпадения одного хеша недостаточно.
- Завершение — атомарный `UPDATE`, который изменяет только строку со статусом `active`. Обновление поездки и запись истории выполняются в одной транзакции.
- HTTP-ошибки возвращаются в формате `application/problem+json` с машиночитаемым `code`.

## Проверки

```bash
make test
make lint
```

`make test` запускает тесты с `-race` и печатает покрытие. `make lint` запускает `golangci-lint`. Также можно проверить компиляцию командой `go build ./...`.

## Структура проекта

- `cmd/trip-service/` — запуск и остановка приложения; сборка зависимостей находится в `internal/container/`.
- `internal/` — слои приложения, инфраструктура и конфигурация.
- `internal/generated/` — код, сгенерированный из OpenAPI и protobuf; вручную его не редактируйте.
- `contracts/` — API-контракты и описание схемы.
- `migrations/` — миграции Goose.

## Архитектура

`main → container → HTTP / gRPC / Kafka → usecase → domain`.
`container` также создаёт репозитории и инфраструктуру PostgreSQL/OTel;
репозитории реализуют интерфейсы потребителей из usecase.
Каждое действие (`create`, `get`, `finish`) имеет отдельный пакет на слоях
HTTP и usecase. Неэкспортируемые интерфейсы расположены в `contract.go`
потребителя: ему нужен только используемый набор операций. Моки генерируются
через `go:generate` и хранятся рядом в `mocks_test.go`.

Домен содержит модель, валидацию и переход `Finish`, не зависит от HTTP,
SQL или OpenTelemetry. Отдельный `model` содержит запись идемпотентности;
модель поездки находится рядом с правилами в `domain/trip`, чтобы не создавать
циклическую зависимость. Транспорт преобразует входной OpenAPI DTO в доменную
модель, ошибки переводит в Problem пакет `http/domainerror`. Контракт OpenAPI
и миграции сохранены.

Создание и завершение записывают поездку и историю в одной транзакции.
Менеджер транзакций переиспользует транзакцию из контекста: это сохраняет
атомарность идемпотентного создания. Завершение сначала блокирует строку
`FOR UPDATE`, затем вызывает доменный переход. Все реализации связываются
в `container.New`; `main` читает env и управляет жизненным циклом.
HTTP, gRPC и consumer переиспользуют одни и те же сценарии работы с поездками.

## Проверки

- `make generate` — обновить OpenAPI, protobuf и gomock-моки. Для protobuf нужен установленный `protoc`.
- `make lint` — архитектурные ограничения depguard и остальные линтеры.
- `make test` — unit/httptest с race detector, покрытие в `coverage.out`
  и итоговая таблица покрытия.
- `make test-integration` — тесты с PostgreSQL и Kafka под тегом `integration`.
  Сначала поднимите окружение через `tripgoctl environment start`,
  проверьте адреса через `tripgoctl connect` и примените `make migrate`.
  Тесты используют случайные UUID и удаляют свои строки; проверка rollback
  вставляет поездку и историю, затем нарушает CHECK истории и проверяет обе таблицы.


## Наблюдаемость

Логгер — `slog`, JSON в stdout, уровень `LOG_LEVEL` (`INFO`, `DEBUG`, `WARN`,
`ERROR`). Handler добавляет `trace_id` и `span_id` из контекста каждой записи.
Бизнес-события пишутся после фактического коммита транзакции, включая внешнюю транзакцию идемпотентности.

| Сигнал | Тип, единица | Атрибуты |
| --- | --- | --- |
| `http.server.request.duration` | histogram, s | `http.request.method`, `http.route`, `http.response.status_code` |
| `http.server.active_requests` | up-down counter | `http.request.method`, `http.route` |
| `db.client.operation.duration` | histogram, s | `db.operation.name`, `db.collection.name`, `error.type` |
| `tripgo.trips.created` | counter | — |
| `tripgo.trips.completed` | counter | — |

`otelpgx` подключён один раз к пулу. Инфраструктурный tracer добавляет
стабильные атрибуты операции/таблицы и длительность в секундах. SQL-параметры
и тела HTTP не экспортируются. На серверных ошибках HTTP спан получает Error
и `error.type=internal_error`. База использует `database_error`.

## Опрос устаревших поездок

```text
PostgreSQL → сканер по тикеру → ограниченная очередь → воркеры → Push Service
POST /positions → коммит в PostgreSQL → отмена ожидающего пуша
```

Сохранение точки и обновление `last_position_at` идут в одной транзакции.
PostgreSQL сохраняет максимум из прежнего времени и `recorded_at` новой точки,
поэтому опоздавшая точка попадает в маршрут и сохраняет более свежую отметку.

Сканер ищет только активные поездки. Сравнение времени происходит в PostgreSQL
по `COALESCE(last_position_at, started_at)`. Поездки, которые дольше всего
ждут координату, идут первыми. Пока задача ждёт или обрабатывается, повторная
постановка той же поездки даёт `duplicate`.

При переполнении FIFO-очереди сканер сразу учитывает `dropped` и пишет `Warn`.
Поездка остаётся в базе, поэтому следующий тик может подобрать её снова.
После коммита координаты воркер пропустит отменённую задачу. В FIFO она
освобождает место, когда воркер вычитает её из канала. Уже начатый пуш
завершается в пределах своего таймаута.

На каждую задачу приходится одна попытка отправить `REQUEST_POSITION`.
Если устройство не ответило, поездка может снова попасть в очередь на
следующем тике. Период тикера задаёт частоту проверок. Фактическое время
между отправками зависит от ожидания в очереди.

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `POSITION_CHECK_INTERVAL` | `30s` | Пауза между тиками сканера |
| `POSITION_STALE_AFTER` | `60s` | Порог устаревания координаты |
| `POSITION_WORKERS` | `4` | Число воркеров |
| `POSITION_QUEUE_SIZE` | `100` | Ёмкость очереди |
| `PUSH_GRPC_ADDR` | из `.env` от `tripgoctl` | Адрес gRPC Push Service |
| `PUSH_REQUEST_TIMEOUT` | `1s` | Лимит одной отправки |
| `SHUTDOWN_TIMEOUT` | из `.env` | Общий бюджет остановки |
| `POSITION_BATCHED_SCAN` | `false` | Включить выборку порциями |
| `POSITION_SCAN_BATCH_SIZE` | `100` | Размер батча при включённой выборке порциями |
| `POSITION_PRIORITY_QUEUE` | `false` | Включить очередь с приоритетом |

В режиме батчей сканер продолжает выборку по паре «время, ID» и прекращает
обход на первом `dropped`. Гистограмма `tripgo.stale_checks.rows_read`
показывает, сколько строк он прочитал за тик. Приоритетная очередь учитывает
возраст задач между тиками. Если она полна, более старая задача вытесняет
самую свежую. При сохранении координаты ожидающая задача удаляется сразу.

После `tripgoctl environment start` и `tripgoctl connect` выполни
`make migrate`, затем `make run`. Доставку команды можно проверить через
`tripgoctl environment logs push-service`. Метрики очереди, занятых воркеров,
результатов проверок и отправок доступны в Prometheus. В Jaeger спан gRPC-вызова находится внутри спана задачи. Спан задачи связан со сканированием
через span link.

## gRPC

`tripgo.trip.v1.TripService` слушает `GRPC_ADDR` (по умолчанию `:9091`) и
предоставляет `CreateTrip`, `GetTrip`, `FinishTrip`, `AddPosition` и
`ListPositions`. Для списка доступны включительные границы `from`, `to`
и ограничение `limit` в порядке времени записи. Включены health check и reflection.

| Ошибка | Код gRPC |
| --- | --- |
| Ошибка валидации | `INVALID_ARGUMENT` |
| `ErrTripNotFound` | `NOT_FOUND` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` |
| `ErrDriverBusy` | `ALREADY_EXISTS` |
| Остальные ошибки | `INTERNAL` |

Push Service вызывается по gRPC через одно соединение с таймаутом
`PUSH_REQUEST_TIMEOUT`. Код ответа записывается в лог и атрибут
`rpc.grpc.status_code` метрики `rpc.client.duration`.

## Kafka

Адрес брокера берётся из `BROKER_BROKERS` в `.env`. Имена топиков и
группы можно задать переменными `TRIP_EVENTS_TOPIC`, `TRIP_COMMANDS_TOPIC`,
`TRIP_COMMANDS_DLQ_TOPIC` и `CONSUMER_GROUP`.

| Топик | Ключ | Заголовки |
| --- | --- | --- |
| `trip.events.v1` | `trip_id` | `event_type=trip.completed`, `event_id`, `content-type=application/json` |
| `trip.commands.v1` | `driver_id` | `content-type=application/json` |
| `trip.commands.v1.dlq` | Ключ исходной команды | Исходные заголовки и `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at` |

Consumer группы `trip-service` обрабатывает сообщения по порядку внутри
партиции и параллельно между партициями. Блокировка по `command_id` удерживается
до конца транзакции. Создание поездки и запись в `processed_commands`
коммитятся вместе. Повтор учитывается как `duplicate`. Ошибка обработки
отправляет исходное сообщение в DLQ. Оффсет коммитится после создания поездки,
обнаружения повтора или подтверждения записи в DLQ. Если DLQ недоступен или коммит
оффсета не подтвердился, consumer восстанавливает чтение с последнего
подтверждённого оффсета.

`TripCompletedEvent` отправляется после коммита завершения поездки.
Событие может потеряться при падении процесса между коммитом и публикацией
или при ошибке публикации. При ошибке брокера завершённая поездка уже сохранена,
HTTP возвращает `200`, а ошибка попадает в лог и
`tripgo.events.published{result="error"}`.

Для ручной проверки опубликуйте валидную, повторную и битую команду через
Redpanda Console по адресу из `tripgoctl connect`. Форматы сообщений описаны
в [контрактах событий](contracts/events/README.md).
