# RepoPulse backend

[Архитектура №916](../../docs/architecture/repopulse_architecture.md),
[контракты по сервисам](../../contracts/README.md),
[миграции по сервисам](migrations/README.md).

Go 1.26. API Gateway обслуживает HTTP. Auth отвечает за сессии, Report — за
чтение отчётов/историю. Analyzer отвечает за сбор Git/GitHub/OSV,
анализаторы, Score и объяснение. Его типизированный интерфейс отделён от HTTP.

```text
cmd/api, cmd/auth, cmd/report, cmd/analyzer  точки входа
internal/api                              HTTP Gateway
internal/auth                             gRPC Auth Service
internal/report                           чтение сохранённых отчётов по gRPC
internal/pkg/grpcerr                      формат gRPC-ошибок
pkg/proto                                 код, сгенерированный из contracts
internal/analyzer                         очередь, безопасный Git и PostgreSQL-хранилище
migrations/auth                            идентичности и сессии
migrations/analyzer                        очередь и снимки
migrations/report                          отчёты и история
```

Из `project/backend`: `go run ./cmd/api`. Проверка процесса:
`curl http://127.0.0.1:8080/health` → `200 {"status":"ok"}`.
Остановка — Ctrl+C. Report запускается с настройками PostgreSQL и gRPC из раздела ниже.
Analyzer открывает PostgreSQL и исполняет очередь; см.
[пошаговый запуск](#запуск-analyzer-с-postgresql).
Auth запускает gRPC-сервер, см. раздел «Auth Service».
Каркас Analyzer запускается через `go run ./cmd/analyzer`.
Работают GET /api/v1/auth/session, POST /api/v1/auth/{guest-session,register,login,logout}
и POST /api/v1/repositories/validate через Auth. Остальные HTTP-маршруты пока
возвращают 501 NOT_IMPLEMENTED; health работает самостоятельно.
Валидация URL не создаёт анализ: POST /analyses реализуется отдельно.
Analyzer запускается через `go run ./cmd/analyzer`.
В С1 работают GET /api/v1/auth/session, POST /api/v1/auth/guest-session и
POST /api/v1/repositories/validate через проверку cookie в Auth. В С2 добавлены
POST /api/v1/analyses и GET /api/v1/analyses/{analysis_id} с тем же Auth-клиентом.
Остальные бизнес-маршруты пока возвращают 501 NOT_IMPLEMENTED.
Валидация URL не создаёт анализ; job появляется только после принятия POST /analyses.

Весь проект с PostgreSQL и автоматическим применением миграций запускается
через [Docker Compose](../../README.md#docker). Goose устанавливается
в отдельный контейнер; на хосте он нужен только для запуска вне Compose.

## Запуск Analyzer с PostgreSQL

Для запуска вне Docker нужны Go 1.26, Git в PATH, запущенная PostgreSQL 17
и её утилиты `psql`/`createdb` в PATH.
Ниже команды для PowerShell, начиная из корня репозитория. В примере PostgreSQL
слушает `127.0.0.1:5432`, административная роль — `postgres`, база и роль
приложения — `repopulse`. Если у вас другие параметры, замените их в командах и DSN.

1. Один раз создайте роль и базу для локальной разработки. `psql` и `createdb`
   запросят пароль административной роли, если он требуется сервером.
   Если роль и база уже существуют, используйте их и переходите к следующему шагу.

   ```powershell
   psql -h 127.0.0.1 -p 5432 -U postgres -d postgres -v ON_ERROR_STOP=1 -c "CREATE ROLE repopulse LOGIN PASSWORD 'local-password';"
   createdb -h 127.0.0.1 -p 5432 -U postgres -O repopulse repopulse
   ```

   `local-password` — пароль роли приложения для этого локального примера.
   Все три схемы `auth`, `analyzer`, `report` создаются миграциями в одной базе.

2. Установите CLI [Goose](https://github.com/pressly/goose), если он ещё не установлен,
   и добавьте каталог установки Go-инструментов в PATH текущего терминала:

   ```powershell
   go install github.com/pressly/goose/v3/cmd/goose@v3.27.0
   $gooseBin = go env GOBIN
   if (-not $gooseBin) { $gooseBin = Join-Path (go env GOPATH) 'bin' }
   $env:Path += ";$gooseBin"
   goose --version
   ```

3. Перейдите в backend и задайте окружение в том же терминале:

   ```powershell
   cd project/backend
   $env:ANALYZER_DATABASE_URL = 'postgres://repopulse:local-password@127.0.0.1:5432/repopulse?sslmode=disable'
   $env:ANALYZER_DATABASE_TIMEOUT = '5s'
   ```

   `.env.example` служит образцом: копирование в `.env` само по себе не задаёт
   окружение процесса. `sslmode=disable` в примере относится к локальной PostgreSQL.

4. Примените миграции в порядке `auth → analyzer → report`, с отдельной таблицей
   версий Goose для каждого каталога:

   ```powershell
   goose -dir migrations/auth -table goose_auth_version postgres "$env:ANALYZER_DATABASE_URL" up
   goose -dir migrations/analyzer -table goose_analyzer_version postgres "$env:ANALYZER_DATABASE_URL" up
   goose -dir migrations/report -table goose_report_version postgres "$env:ANALYZER_DATABASE_URL" up
   ```

   Каждая команда должна завершиться успешно. Применение миграций и их откат
   подробнее описаны в [README миграций](migrations/README.md).

5. Запустите Analyzer из `project/backend`:

   ```powershell
   go run ./cmd/analyzer
   ```

   Успешный запуск подтверждает JSON-лог с `service: analyzer-service` и
   `msg: Analyzer queue ready`. Процесс опрашивает очередь;
   остановка — `Ctrl+C`, в логе появится `Service stopped`.

Analyzer забирает принятые queued-задания из PostgreSQL и получает Git. Он
не открывает HTTP/gRPC-порт: HTTP-запуск/статус — #18478. Сборка безопасных входов
#18479 реализована в `application/snapshot`: `app.RunWithInputs` связывает
реальные `snapshot.Collector` и `snapshot.Calculator` с исполнителем. Коллектор
передаёт типизированные значения и состояния использованных scopes; калькулятор
получает готовый снимок для расчёта без повторных запросов к источникам.
[Правила сборки, неизвестности и подключения](../../docs/architecture/analyzer-inputs.md).
Произвольный `worker.Processor` по-прежнему подключается через `app.RunWithProcessor`.
Штатный `cmd/analyzer` подключает `application/activity.Processor`: реальные входы
основной ветки проходят расчёт, сборку снимка и атомарную публикацию отчёта активности.
`GET /health` на порту 8080 относится к API Gateway.
[Очередь, лимиты, подключение Processor и проверки](../../docs/architecture/analyzer-execution.md).

Если запуск завершается с `ANALYZER_DATABASE_URL is required`, проверьте окружение
текущего терминала. `analyzer database is unavailable` означает, что нужно проверить
работу PostgreSQL, адрес и реквизиты DSN. При `apply auth/analyzer/report migrations`
примените все три набора миграций к той же базе, которая указана в DSN.

## Подключение GigaChat (#18537)

Реализован серверный HTTP-адаптер GigaChat 2 Lite (`GigaChat-2`) по
[FR-29, примечание 11](https://ai.nsu.ru/issues/18353#note-11).
Настройки ниже читаются из окружения процесса Analyzer; `.env` автоматически
не загружается. Для Compose переменные передаются только контейнеру Analyzer.

| Переменная | Значение по умолчанию / назначение |
| --- | --- |
| `GIGACHAT_CREDENTIALS` | Пусто; серверный Basic-ключ OAuth, без префикса `Basic `. Не добавлять в Git и журналы |
| `GIGACHAT_ACCOUNT_ID` | Пусто; обязательный при наличии ключа, непустой несекретный идентификатор аккаунта. Один и тот же для всех его ключей и реплик |
| `GIGACHAT_MODEL` | `GigaChat-2` |
| `GIGACHAT_ENDPOINT` | `https://api.giga.chat/v1/chat/completions` |
| `GIGACHAT_OAUTH_ENDPOINT` | `https://ngw.devices.sberbank.ru:9443/api/v2/oauth` |
| `GIGACHAT_SCOPE` | `GIGACHAT_API_PERS` |
| `GIGACHAT_CA_FILE` | Пусто; необязательный PEM-набор доверенных CA. Путь внутри среды процесса; в Compose файл нужно отдельно смонтировать read-only |

Настроить окружение через принятый в развёртывании механизм секретов и запустить
`go run ./cmd/analyzer` либо `docker compose up -d --build analyzer` из корня.
Ключи аккаунта не создаются автоматически. Проверка TLS всегда включена;
в случае отсутствия доверенного сертификата следует предоставить доверенный
CA-файл, а не отключать проверку. HTTP разрешён только для loopback-тестов.

OAuth выполняется фоновым компонентом жизненного цикла приложения, вне job.
Токен хранится только в памяти и обновляется за минуту до `expires_at`;
после сбоя обновления повторная проверка не чаще раза в 30 секунд. Генерация
не получает новый токен и не делает повторов. Пока действующего токена нет,
сохраняется fallback. Остановка приложения отменяет OAuth и дожидается фонового
компонента. Basic-ключ и токен не передаются в отчёт, запрос генерации или журнал.

Один вызов генерации занимает non-blocking advisory lock PostgreSQL по
`GIGACHAT_ACCOUNT_ID`: занятый аккаунт даёт fallback без ожидания освобождения.
Это работает между процессами, использующими одну БД. Получение соединения для
проверки слота ограничено 100 мс; слот освобождается и при отмене запроса.
Одну учётную запись нельзя одновременно использовать вне этого механизма
или в развёртываниях с разными БД, если требуется общий лимит аккаунта.

### Каталог и штатный запуск

Штатные RunWithProcessor и OpenWorker подключают
application/explanation.RecommendationCatalog. Он использует существующие
catalog.Options и catalog.ValidateSelections: отправляет только версии каталога,
ID пар finding/recommendation и разрешённые тексты short/expanded.
Сырые исходники, снимки, значения секретов и ключи в запрос генерации не входят.
Ответ проверяется целиком: лишние поля/JSON, неизвестные ID, пропуски и дубли
отклоняются без частичного применения. AI выбирает вариант, а не создаёт
оценки, находки или действия.

RunWithExplanationCatalog позволяет явно подменить каталог; nil отключает
генерацию на этом пути. Численный Calculate/Replay не обращается к AI.

Для локального Compose создайте project/backend/.env по .env.example,
задайте GIGACHAT_CREDENTIALS без префикса Basic и GIGACHAT_ACCOUNT_ID.
Файл окружения передаётся явно из корня:

~~~sh
docker compose --env-file project/backend/.env up -d --build analyzer
~~~

Для доверенного CA создайте игнорируемый docker-compose.override.yml
(именно с дефисом после docker), указав путь внутри контейнера и read-only mount:

~~~yaml
services:
  analyzer:
    environment:
      GIGACHAT_CA_FILE: /certs/gigachat-ca.pem
    volumes:
      - ./project/backend/certs/russian-trusted-root-ca.pem:/certs/gigachat-ca.pem:ro
~~~

Без findings используется `no_findings`; без настройки — `ai_not_configured`;
без каталога, токена, свободного слота или при отказе — `ai_unavailable`;
при отсутствии бюджета/тайм-ауте — `ai_timeout`; неверный ответ —
`ai_invalid_response`. Это существующие коды контракта, новые коды не вводятся.
При готовом каталоге short подготавливается для всего набора до сети.
Изменяются только текст, variant_id и метаданные объяснения.
Модель берётся из достоверного `model` успешного ответа провайдера, включая
допустимую числовую версию после `:`. Без ответа с подтверждённой моделью — null;
настройка `GIGACHAT_MODEL` сама по себе не доказывает исполнение модели.

Проверки адаптера и границы подключения:

```sh
go test -race ./internal/analyzer/adapter/out/gigachat ./internal/analyzer/application/explanation ./internal/analyzer/application/worker
```

Проверка межпроцессного слота использует изолированную тестовую БД и
`REPOPULSE_TEST_DATABASE_URL` по разделу интеграционных проверок ниже.
Реальный smoke требует серверных реквизитов, доверенных CA и находок в отчёте.
Протокол приёмки должен содержать report_id, сборку, фактическую модель,
версии и `ai_catalog_selection`, а также отдельные отрицательные проверки.
Чтение сохранённого отчёта, истории и F5 не запускает этот адаптер.

### Проверка реального подключения 02.12.2026

Проверка выполнена из Docker-среды Analyzer с реквизитами, переданными
пользователем через окружение. Ключ и токены не выводились и не сохранялись
в Git. OAuth успешно выдал действующий токен; GET /v1/models подтвердил
доступность GigaChat-2 для настроенного аккаунта.

Один вызов production-адаптера на двух явно синтетических контрольных парах
получил ответ модели `GigaChat-2:2.0.30.01`. Оба выбора прошли отдельную проверку
фиксированного контрольного набора: точные пары, допустимые short/expanded,
отсутствие дублей и лишних полей/JSON. Счётчик HTTPLLM составил ровно одну
попытку. Это проверка транспорта реальной модели; каталог/валидатор #18536
не использовался, отчёт не публиковался, report_id отсутствует.
На момент той проверки сквозная приёмка штатного анализа оставалась зависимой от #18536;
текущее подключение каталога описано выше.

При проверке выявлены и исправлены два отказа: отсутствие доверенного CA
в Alpine-контейнере и унаследованный ALPN h2 при HTTP/1-транспорте.
Для ALPN добавлен TLS-регрессионный тест с сервером HTTP/2.
Автоматический повтор генерации при этих отказах не выполнялся.

Для локального Docker-подключения создан игнорируемый
`docker-compose.override.yml`: он задаёт `GIGACHAT_CA_FILE` и монтирует
`project/backend/certs/russian-trusted-root-ca.pem` только для чтения.
Сертификат получен с официального источника, указанного в
[документации GigaChat](https://developers.sber.ru/docs/ru/gigachat/certificates),
с включённой проверкой TLS при скачивании. SHA-256 PEM-файла:
`936a43fea6e8e525bcc0f81acd9c3d21b4fc4b9b68acea7906d698005afc6504`.
На другой машине этот локальный override и CA-файл нужно подготовить отдельно.
Системное хранилище Windows не менялось, TLS-проверка не отключалась.
При создании контейнера из нового терминала серверные реквизиты нужно снова
передать через окружение либо штатный механизм секретов развёртывания.

## Расчёт Score и воспроизведение снимка

Модуль `internal/analyzer/application/scoring` считает три метрики активности
и категорию по конфигурации из принятой версии анализа (`rhs-mvp-1.1.0` или `rhs-mvp-1.2.0`), проверяет версии и повторяет расчёт
по сохранённому снимку. Данные подготовленного Git-сборщика принимает через
`Engine.Activity`; готовые `MetricInput` — через `Engine.ActivityFromInputs`.
[Входы, формулы, полнота, версии и подключение](../../docs/architecture/activity-scoring.md).

Конфигурация встроена в бинарный файл; дополнительных переменных окружения нет.
`Engine.Calculate` строит отчёт по 12 нормализованным входам. `Engine.Replay`
повторяет тот же расчёт по сохранённому `domain.Snapshot` без доступа к Git,
OSV или GitHub. Несовместимая версия конфигурации приводит к ошибке.
Численные нули участвуют в оценке; неподтверждённые метрики исключаются
из суммы весов, но остаются в знаменателе покрытия. Без рассчитанных категорий
`overall_score` равен `null`. Баллы и фактические веса хранятся без округления.
Сбор и сохранение/выдача подключены в #18490/#18491.
[Жизненный цикл и проверки отчёта](../../docs/architecture/activity-report.md).

Проверка: `go test -race ./internal/analyzer/application/scoring`.

## Переменные окружения

Приложение читает окружение процесса. `.env.example` содержит примеры;
файлы `.env` автоматически не загружаются.

| Переменная | По умолчанию | Область |
| --- | --- | --- |
| `LOG_LEVEL` | `info` | Все сервисы; `debug/info/warn/error` |
| `HTTP_ADDR` | `127.0.0.1:8080` | API |
| `HTTP_READ_HEADER_TIMEOUT` | `5s` | API |
| `HTTP_READ_TIMEOUT` | `15s` | API |
| `HTTP_WRITE_TIMEOUT` | `35s` | API; больше AUTH_REQUEST_TIMEOUT + GITHUB_CHECK_TIMEOUT + 3s |
| `HTTP_IDLE_TIMEOUT` | `60s` | API |
| `SHUTDOWN_TIMEOUT` | `10s` | API, Auth |
| `AUTH_GRPC_TARGET` | `127.0.0.1:9090` | API; адрес gRPC Auth, в Compose `auth:9090` |
| `AUTH_REQUEST_TIMEOUT` | `3s` | API; каждый RPC; суммарный бюджет Auth и GitHub должен помещаться в HTTP_WRITE_TIMEOUT |
| `PUBLIC_ORIGIN` | `http://localhost:3000` | API; точный Origin frontend для POST гостя, регистрации, входа, выхода, проверки URL и запуска анализа |
| `COOKIE_SECURE` | `true` | API; в локальном HTTP Compose — false, для HTTPS — true |
| `GITHUB_CHECK_TIMEOUT` | `25s` | API; бюджет GitHub-проверки, меньше HTTP_WRITE_TIMEOUT |
| `GITHUB_TOKEN` | пусто | API и Analyzer. Токен разрешает читать данные GitHub, в том числе обязательность проверок на публичных PR через GraphQL. |
| `AUTH_GRPC_ADDR` | `127.0.0.1:9090` | Auth; host:port gRPC-сервера |
| `AUTH_DATABASE_URL` | — (обязательна) | Auth; строка подключения PostgreSQL, не логируется |
| `AUTH_GUEST_SESSION_TTL` | `24h` | Auth; срок гостевой сессии, FR-27; меняется только для разработки |
| `AUTH_ACCOUNT_SESSION_TTL` | `168h` | Auth; срок сессии аккаунта, FR-27; меняется только для разработки |
| `AUTH_ARGON2_MEMORY_KIB` | `19456` | Auth; память Argon2id, 19456–262144 КиБ |
| `AUTH_ARGON2_TIME` | `2` | Auth; число проходов Argon2id, 1–10 |
| `AUTH_ARGON2_THREADS` | `1` | Auth; параллелизм Argon2id, 1–8 |
| `AUTH_ARGON2_KEY_LEN` | `32` | Auth; длина ключа Argon2id, 16–64 байт |
| `AUTH_ARGON2_SALT_LEN` | `16` | Auth; длина соли Argon2id, 16–64 байт |
| `ANALYZER_DATABASE_URL` | обязательно | API и Analyzer; DSN общей PostgreSQL |
| `ANALYZER_DATABASE_TIMEOUT` | `5s` | API и Analyzer; срок открытия подключения |
| `ANALYZER_VERSIONS` | обязательно | API; JSON с восемью версиями common.Versions, пример в .env.example |

Неверные и явно пустые значения приводят к ошибке запуска.
| `ANALYZER_DATABASE_URL` | обязательно | Analyzer; DSN общей PostgreSQL |
| `ANALYZER_DATABASE_TIMEOUT` | `5s` | Analyzer; срок открытия подключения |
| `ANALYZER_POLL_INTERVAL` | `1s` | Пауза пустой очереди, максимум 1 минута |
| `ANALYZER_TIMEOUT` | `320s` | Общий срок job, включая Git, обработку, объяснение и сохранение |
| `ANALYZER_GIT_TIMEOUT` | `60s` | Общий срок операций Git вне отдельного сбора графа активности профиля `github-mvp-1.2.0` |
| `ANALYZER_GIT_MAX_BYTES` | `104857600` | Прочитанные из сети Git-данные, байты |
| `ANALYZER_GIT_MAX_PATHS` | `50000` | Пути дерева зафиксированной ревизии |
| `ANALYZER_GIT_MAX_COMMITS` | `10000` | Уникальные коммиты из объявленных heads/tags и зафиксированной ревизии |
| `ANALYZER_TEMP_DIR` | системная временная директория | Родитель временных bare-репозиториев |

Лимиты профиля можно только уменьшать. Неверные и явно пустые значения
числовых параметров приводят к ошибке запуска.
В PowerShell: `$env:HTTP_ADDR = "127.0.0.1:9090"; go run ./cmd/api`.
В Bash: `HTTP_ADDR=127.0.0.1:9090 go run ./cmd/api`.

Для API запуска нужны ANALYZER_DATABASE_URL, применённые миграции и
ANALYZER_VERSIONS. В профиле `github-mvp-1.2.0` граф активности имеет отдельные
лимиты в 50 000 коммитов и 120 с внутри общего бюджета job. В Bash JSON задаётся с внешними одинарными кавычками:
`export ANALYZER_VERSIONS='{"schema":"mvp-contract-1.1.0","methodology":"rhs-mvp-1.2.0","scoring_config":"rhs-mvp-1.2.4","collector_profile":"github-mvp-1.2.0","secret_rules":"secrets-mvp-1.0.0","recommendation_catalog":"recommendations-mvp-1.0.0","explanation_schema":"catalog-selection-1.0.0","prompt":"catalog-selection-1.0.0"}'`.
Укажите версии фактически выбранных правил. API фиксирует их при принятии и
не заменяет текущими при чтении. Docker Compose передаёт эти настройки API;
вне Compose их задаёт разработчик, миграции применяются через Goose вручную.

Отправка резервируется до GitHub: повтор owner/request_id не создаёт job.
Повтор ещё проверяемой отправки даёт SUBMISSION_PENDING, смена URL —
SUBMISSION_CHANGED. Чтение failed возвращает HTTP 200; ошибка чтения —
отдельную HTTP-ошибку. Используются общий PUBLIC_ORIGIN и AUTH_REQUEST_TIMEOUT.
Текущий Auth подтверждает гостя; account cookie без подтверждения возвращает
SESSION_EXPIRED и не превращается в гостевой запуск.
Analyzer выполняет очередь и сохраняет отчёт об активности, документации и файловых признаках тестов.
GET /api/v1/reports/{report_id} читает его через Report Service с проверкой владельца.
Sources, причины и ограничения передаются в сохранённом виде.

Логи пишутся в stdout в JSON. Логгер передаётся через контекст:
`logger.With(ctx, log)` и `logger.From(ctx)`. Если его нет в контексте,
`From` возвращает `slog.Default()`.

## Auth Service

gRPC-сервис по контракту [auth.proto](../../contracts/auth/v1/auth.proto):
AuthService (Register, Login, CreateGuestSession, GetSessionContext, ResolveContext, Logout) и
стандартный health-check `grpc.health.v1.Health`. Все методы реализованы:
регистрация и вход по FR-27 (пароль — Argon2id), гостевые и аккаунтные сессии,
идемпотентный выход с отзывом только текущей сессии.

### Локальный запуск

Нужны PostgreSQL, применённая миграция схемы `auth` и переменная
`AUTH_DATABASE_URL`; без неё сервис не стартует. Команды — из `project/backend`.

1. PostgreSQL. Пример с Docker (данные удаляются при остановке контейнера):

   ```sh
   docker run -d --rm --name repopulse-postgres -e POSTGRES_PASSWORD=postgres \
     -e POSTGRES_DB=repopulse -p 127.0.0.1:5432:5432 postgres:17-alpine
   export AUTH_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/repopulse?sslmode=disable'
   ```

2. Миграция auth применяется вручную через [Goose](https://github.com/pressly/goose),
   при старте сервиса она не запускается (см. [README миграций](migrations/README.md)):

   ```sh
   go install github.com/pressly/goose/v3/cmd/goose@latest
   goose -dir migrations/auth -table goose_auth_version postgres "$AUTH_DATABASE_URL" up
   ```

3. Запуск сервиса:

   ```sh
   go run ./cmd/auth
   AUTH_GRPC_ADDR=127.0.0.1:9191 go run ./cmd/auth   # другой адрес
   ```

При старте сервис подключается к БД и проверяет её через ping; при ошибке
процесс завершается с кодом 1. В логе появится `gRPC server listening`.
Остановка — Ctrl+C: health переходит в `NOT_SERVING`, сервер завершает
активные вызовы не дольше `SHUTDOWN_TIMEOUT`, затем закрывается пул соединений.
Сервер работает без TLS; внешняя достижимость и защита соединений задаются
конфигурацией запуска.

### Проверка

Health-check — через
[grpc-health-probe](https://github.com/grpc-ecosystem/grpc-health-probe):

```sh
go install github.com/grpc-ecosystem/grpc-health-probe@latest
grpc-health-probe -addr=127.0.0.1:9090                                  # status: SERVING
grpc-health-probe -addr=127.0.0.1:9090 -service=repopulse.auth.v1.AuthService
```

Методы — через [grpcurl](https://github.com/fullstorydev/grpcurl)
(`go install github.com/fullstorydev/grpcurl/cmd/grpcurl@latest`). Reflection
не включён, поэтому контракт передаётся явно; `-import-path` указывает на
корневую папку `contracts`.

```sh
# Новая гостевая сессия: token (значение cookie repopulse_guest) и SessionInfo
grpcurl -plaintext -import-path ../../contracts -proto auth/v1/auth.proto \
  -H 'x-request-id: local-1' -d '{}' \
  127.0.0.1:9090 repopulse.auth.v1.AuthService/CreateGuestSession

# Проверка гостя: guestSessionId (id principal) и guestExpiresAt
grpcurl -plaintext -import-path ../../contracts -proto auth/v1/auth.proto \
  -d '{"guest_token": "<token из ответа выше>"}' \
  127.0.0.1:9090 repopulse.auth.v1.AuthService/ResolveContext

# Регистрация (без входа) и вход: token — значение cookie repopulse_session
grpcurl -plaintext -import-path ../../contracts -proto auth/v1/auth.proto \
  -d '{"login": "FlameX", "password": "correct horse battery"}' \
  127.0.0.1:9090 repopulse.auth.v1.AuthService/Register
grpcurl -plaintext -import-path ../../contracts -proto auth/v1/auth.proto \
  -d '{"login": "flamex", "password": "correct horse battery"}' \
  127.0.0.1:9090 repopulse.auth.v1.AuthService/Login

# Аккаунт: userId и accountExpiresAt; выход отзывает только эту сессию
grpcurl -plaintext -import-path ../../contracts -proto auth/v1/auth.proto \
  -d '{"account_token": "<token из Login>"}' \
  127.0.0.1:9090 repopulse.auth.v1.AuthService/ResolveContext
grpcurl -plaintext -import-path ../../contracts -proto auth/v1/auth.proto \
  -d '{"account_token": "<token из Login>"}' \
  127.0.0.1:9090 repopulse.auth.v1.AuthService/Logout
```

Через Gateway (HTTP) те же сценарии проверяются curl. Запросы изменения состояния
требуют `Origin`, равный `PUBLIC_ORIGIN`; для локального HTTP запустите API с
`COOKIE_SECURE=false`, иначе curl не отправит Secure-cookie обратно:

```sh
O='Origin: http://localhost:3000'; J='Content-Type: application/json'
curl -i -H "$O" -H "$J" -d '{"login":"FlameX","password":"correct horse battery"}' \
  http://127.0.0.1:8080/api/v1/auth/register                       # 201, cookie нет
curl -i -c jar -H "$O" -H "$J" -d '{"login":"flamex","password":"correct horse battery"}' \
  http://127.0.0.1:8080/api/v1/auth/login                          # 200, repopulse_session
curl -i -b jar http://127.0.0.1:8080/api/v1/auth/session           # account.login = flamex
curl -i -b jar -c jar -H "$O" -X POST http://127.0.0.1:8080/api/v1/auth/logout   # 204
```

Для неизвестного, истёкшего или отозванного токена ResolveContext возвращает
`{}` — гостевые поля отсутствуют. grpcurl печатает поля в camelCase.
Созданные записи видны в таблицах `auth.principals` и `auth.sessions`;
в БД хранится только SHA-256 хэш токена.

Ошибки возвращаются по [docs/errors.md](../../docs/errors.md): gRPC status и
`common.v1.ApiError` в trailing metadata `repopulse-error-bin`; `trace_id`
берётся из входящей metadata `x-request-id`. Пакет `internal/pkg/grpcerr`
содержит interceptor и ошибки некорректного запроса (`INVALID_ARGUMENT` /
`VALIDATION_FAILED` с первой ошибкой каждого поля в `field_errors`) и
недоступного пользователя (`UNAUTHENTICATED` / `INVALID_CREDENTIALS`,
«Неверный логин или пароль»). Прочие ошибки скрываются как `INTERNAL_ERROR`.

Порты хранилищ (`UserRepository`, `TokenRepository`, `GuestRepository`) объявлены
в `internal/auth/application/auth/ports.go`, реализации на PostgreSQL —
в `internal/auth/adapter/out/repository`. Валидаторы логина и пароля FR-27 —
`internal/auth/domain/credentials.go`.

### Генерация кода из proto

Сгенерированный код `pkg/proto` хранится в репозитории. После изменения
`contracts/common/v1/common.proto` или `contracts/auth/v1/auth.proto`
выполните из `project/backend` (нужен установленный `protoc`):

```sh
go install tool          # protoc-gen-go и protoc-gen-go-grpc из go.mod
go generate ./pkg/proto
```

## Контракты

[OpenAPI Gateway](../../contracts/gateway/v1/openapi.json) задаёт HTTP.
JSON Schema и `.proto` разделены по сервисам в `contracts/`.
[Карта полей](../../docs/field-map.md) описывает обе формы данных,
[flow](../../docs/architecture/data-flow.md) — их передачу и сохранение.
Код классов контрактов каждый сервис получает своими инструментами.

Каркас Gateway содержит локальную структуру ErrorEnvelope для существующих
ответов ошибок: trace_id (X-Request-ID) и field_errors. request_id отправки анализа
остаётся отдельным ключом.

## Проверки

Из `project/backend`: `go test -race ./...`, `go vet ./...`, `go build ./...`.
[Результат технической проверки Git](../../docs/git-check.md).

## Хранение анализа

Внутренние сценарии `internal/analyzer/application/storage` связаны с PostgreSQL
адаптером через `app.OpenStorage`. Для `go run ./cmd/analyzer` задайте
`ANALYZER_DATABASE_URL` и заранее примените [миграции](migrations/README.md).
Процесс проверяет соединение и исполняет очередь через `application/worker`.
HTTP, нормализация реальных входов и история профиля подключаются отдельными задачами.

- `CreateAccepted` сохраняет уже проверенный репозиторий, серверные UUID,
  Owner из доверенного Auth VerifiedContext, момент оценки, окно активности по принятой методике и версии.
  Повтор пары Owner/request_id возвращает прежний анализ; другой URL отклоняется.
  Это операция хранения принятого задания, а не полный HTTP CreateAnalysis:
  резервация отправки до GitHub и обработка переноса URL относятся к его оркестрации.
- `Start` — прежняя одиночная операция перевода queued в running. Фоновый
  исполнитель использует атомарный `Claim` с `FOR UPDATE SKIP LOCKED`,
  фиксацией collecting_git, started_at и deadline_at.
- `Complete` принимает только типизированные входы и вычисленный результат.
  Metadata снимка/отчёта формируется из сохранённого анализа. Под блокировкой строки
  одна транзакция записывает snapshot, зависимости, уязвимости, report и completed.
  Повторное завершение отклоняется; ошибка записи откатывает все изменения.
- `Get` и `GetResult` проверяют Owner и срок контекста. Исходный guest сохраняет
  доступ после входа при действующем гостевом контексте; отчёт не переносится
  владельцу аккаунта. Чтение не вызывает внешние источники.

Снимок соответствует `contracts/analyzer/v1/schemas.json`: все 12 метрик,
полнота/причины, nullable значения, версии профилей, npm/Maven/Go с origins.
Значения секретов и исходные строки не являются полями модели. Для secret_match
перед записью строится описание только из разрешённого типа находки; текстовый
raw_value SEC_SECRETS отклоняется. Коллекторы и расчёт должны передавать безопасные
нормализованные факты, а не произвольный текст файлов/ошибок.

Интеграционные тесты используют `REPOPULSE_TEST_DATABASE_URL` подключения к
тестовой PostgreSQL с правом CREATE DATABASE. Для каждого прогона создаётся
отдельная БД `repopulse_storage_<случайный UUID>`, применяются foundation Up,
проверяются round trip, доступ, гонки, rollback, конкурентная очередь и
однократная публикация частичного результата, затем Down/Up и удаление этой БД.
Без переменной этот тест пропускается; CI поднимает PostgreSQL 17 и запускает его
вместе с `go test -race`. Не указывайте производственную БД.

Пример PowerShell:

```powershell
$env:REPOPULSE_TEST_DATABASE_URL = 'postgres://test_user:test_password@127.0.0.1:5432/postgres?sslmode=disable'
go test -race ./...
```


## Report Service

Report читает опубликованные строки схемы report. Сначала примените миграции
в порядке auth → analyzer → report через Goose либо запустите Docker Compose.
Вне Compose выполните из `project/backend` в отдельном PowerShell:

```powershell
$env:REPORT_DATABASE_URL = 'postgres://repopulse:local-password@127.0.0.1:5432/repopulse?sslmode=disable'
$env:REPORT_GRPC_ADDR = '127.0.0.1:9091'
go run ./cmd/report
```

Готовность подтверждается логом `Report gRPC ready`. Остановка — Ctrl+C.
Затем запустите Auth, API и Analyzer по инструкциям выше. API использует
REPORT_GRPC_TARGET=127.0.0.1:9091, в Compose — report:9091.
В конфигурации процесса задаются следующие параметры.

| Параметр | Значение по умолчанию | Назначение |
|---|---|---|
| REPORT_DATABASE_URL | обязательный | Report, та же PostgreSQL с миграцией report |
| REPORT_GRPC_ADDR | 127.0.0.1:9091 | Адрес сервера Report |
| REPORT_DATABASE_TIMEOUT | 5s | Подключение и верхняя граница времени RPC |
| REPORT_GRPC_TARGET | 127.0.0.1:9091 | API, адрес Report |
| REPORT_REQUEST_TIMEOUT | 3s | API, срок RPC чтения отчёта, входит в HTTP_WRITE_TIMEOUT вместе с Auth |
| SHUTDOWN_TIMEOUT | 10s | Срок завершения активных RPC |

После POST /api/v1/analyses дождитесь completed через GET /api/v1/analyses/{analysis_id}.
Используйте возвращённый report_id для GET /api/v1/reports/{report_id} с исходной
cookie. Повторное чтение сохраняет результат. HTTP 404 означает недоступный отчёт,
401 — необходимость восстановить сессию, 503 — возможность повторить чтение позже.
[Метаданные, полнота, эталоны и права](../../docs/architecture/activity-report.md).
