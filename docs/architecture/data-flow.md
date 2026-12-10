# Движение данных RepoPulse по контрактам

Основа: [архитектура №916](https://ai.nsu.ru/documents/916),
[описание контрактов](../../contracts/README.md),
[HTTP операции](../../contracts/gateway/README.md),
[поля JSON и gRPC](../field-map.md).
Это flow реализации MVP. Подключены гостевые HTTP-сессии, предварительная
проверка репозитория, принятие отправки и чтение статуса через общий Auth-клиент.
В #18476 реализованы очередь Analyzer и безопасное чтение Git; #18479 собирает
и передаёт на сохранение безопасные нормализованные входы. #18491 подключает
расчёт активности, публикацию и выдачу сохранённого отчёта через Report gRPC/HTTP.
[Текущий путь отчёта и проверки](activity-report.md).

## Границы и представления

```mermaid
flowchart LR
    Frontend[Frontend] -->|HTTP JSON| ApiGateway[API Gateway]
    ApiGateway -->|gRPC: SessionTokens / VerifiedContext| AuthService[Auth Service]
    ApiGateway -->|внутренние команды / результаты| Analyzer[Analyzer]
    ApiGateway -->|gRPC: GetReportQuery / Report| ReportService[Report Service]
    Analyzer -->|gRPC: ReusableReportQuery / Result| ReportService
    AuthService --> AuthStorage[(auth: идентичности и сессии)]
    Analyzer --> AnalyzerStorage[(analyzer: отправки, очередь, снимки)]
    Analyzer --> ReportStorage[(report: сохранённые отчёты)]
    ReportService --> ReportStorage
```

Хранилища на диаграмме — схемы одной PostgreSQL. Gateway проверяет HTTP,
получает проверенный контекст и переносит поля между HTTP DTO и внутренними
сообщениями. Auth и Report имеют сетевые gRPC-контракты. Analyzer — компонент
backend; ValidateRepository/CreateAnalysis/GetAnalysis описаны как внутренние
операции, отдельный сетевой RPC для них не объявлен.

## Сессии и владелец

| Действие | Данные и вызов | Что получает браузер |
|---|---|---|
| Регистрация | Credentials → Auth.Register → RegistrationResult | Подтверждение создания; вход выполняется отдельно |
| Вход | Credentials → Auth.Login → IssuedSession | SessionInfo; token из IssuedSession устанавливается account cookie |
| Продолжение гостем | Проверка guest cookie через GetSessionContext; при отсутствии действующего гостя Auth.CreateGuestSession(Empty) → IssuedSession | SessionInfo и guest cookie; действующая гостевая сессия не продлевается |
| Сведения для UI | Cookie → SessionTokens → Auth.GetSessionContext → SessionContext | account/guest с kind/login/expires_at либо null; токены и ID не возвращаются |
| Проверка контекста | Cookie → SessionTokens → Auth.ResolveContext → VerifiedContext | Gateway использует только проверенные идентичности и сроки |
| Выход | Текущая account cookie → LogoutCommand.account_token → Auth.Logout → Empty | 204 и удаление account cookie; независимые сессии и guest сохраняются |

VerifiedContext может содержать и user_id, и guest_session_id. На новом запуске
Owner выбирается один раз: действующий аккаунт имеет приоритет, иначе исходный
действующий гость. Owner.id — серверный principal_id, не GitHub owner и не токен.
Owner сохраняется в submissions/analyses/snapshot/report и не меняется после входа.

Для чтения Report проверяется соответствие сохранённого Owner одному из
действующих контекстов. Гостевой отчёт доступен исходному гостю и после входа
при сохранённой guest cookie, но не переносится в историю аккаунта. Истёкшая
предъявленная account cookie не приводит к незаметному гостевому запуску:
возвращается ошибка сессии, продолжение гостем — отдельное действие пользователя.

Для GET /auth/session добавлен отдельный RPC GetSessionContext(SessionTokens).
Gateway явно преобразует SessionInfo в HTTP DTO и не читает БД Auth.
Auth возвращает сведения об аккаунте (kind, нормализованный login, expires_at) и
о госте. Отсутствующие, истёкшие и отозванные cookie дают null в своём поле.
GET без действующих сессий возвращает 200 с account=null и guest=null.
Предъявленная account cookie без подтверждения Auth даёт 401 SESSION_EXPIRED,
даже при действующем госте. Frontend не перехватывает эту ошибку для смены владельца.

При пустом контексте frontend создаёт гостя через POST /auth/guest-session и
повторным GET подтверждает сохранность cookie перед запросом валидации.
POST повторно использует действующего гостя: тот же токен и первоначальный срок,
ответ 200 вместо 201. Cookie HttpOnly, SameSite=Lax, Path=/api/v1, без Max-Age/Expires.
Secure включён по умолчанию; COOKIE_SECURE=false используется только для локального
HTTP в Compose. POST guest-session, repositories/validate, analyses, auth/register,
auth/login и auth/logout требуют Origin, точно совпадающий с PUBLIC_ORIGIN; чужой
или отсутствующий Origin даёт CSRF_REJECTED.

Регистрация и вход (FR-27). Auth нормализует и проверяет поля, проверка занятости
и учётных данных идёт только после прохождения формата обоими полями. Регистрация
создаёт ровно один аккаунт: уникальность нормализованного login обеспечивает UNIQUE
в auth.principals, конкурентная вставка получает LOGIN_TAKEN; сессия не создаётся.
Пароль хэшируется Argon2id после NFC. Неизвестный login и неверный пароль дают
одинаковый INVALID_CREDENTIALS; для неизвестного login выполняется проверка против
хэша-пустышки, чтобы время ответа не раскрывало существование аккаунта. Сбой БД,
хэша или Auth — INTERNAL_ERROR либо AUTH_UNAVAILABLE, не «неверный пароль».

Каждый вход создаёт новую независимую account session на AUTH_ACCOUNT_SESSION_TTL
(по умолчанию 168 часов) без продления; в момент expires_at сессия уже недействительна.
Гостевой контекст при входе не меняется: ResolveContext возвращает оба контекста,
а Analyzer выбирает владельца новой операции — аккаунт, если он действителен.

Выход отзывает только предъявленную account session (revoked_at), не трогая другие
сессии аккаунта и гостя. Повтор, отсутствующая или неизвестная cookie — успех без
изменений; первоначальное время отзыва сохраняется. Отозванный токен больше не
проходит ResolveContext и GetSessionContext.


## Проверка URL и отправка анализа

```mermaid
sequenceDiagram
    participant Frontend
    participant ApiGateway as API Gateway
    participant AuthService as Auth Service
    participant Analyzer
    participant PostgreSQL
    Frontend->>ApiGateway: POST /analyses: CreateAnalysisRequest
    ApiGateway->>AuthService: ResolveContext(SessionTokens из cookie)
    AuthService-->>ApiGateway: VerifiedContext
    ApiGateway->>Analyzer: CreateAnalysisCommand(context, request)
    Analyzer->>PostgreSQL: Найти или зарезервировать owner_id + request_id
    alt Отправка уже существует
        PostgreSQL-->>Analyzer: Сохранённый URL и исход
        Analyzer-->>ApiGateway: Тот же результат / SUBMISSION_CHANGED / SUBMISSION_PENDING
    else Новая отправка
        Analyzer->>Analyzer: Проверить URL и публичность GitHub
        Analyzer->>PostgreSQL: Зафиксировать repository, t, окно, версии и queued
        Analyzer-->>ApiGateway: CreateAnalysisResponse
    end
    ApiGateway-->>Frontend: 202 accepted / 200 reused / ErrorEnvelope
```

1. Frontend формирует стабильный request_id (UUID отправки) и URL. Он сохраняет
   request_id при потере ответа и обновлении страницы; самостоятельный новый запуск
   получает новый ID. request_id отделён от диагностического trace_id.
2. Gateway проверяет тело/Origin, Auth проверяет cookie, Analyzer получает
   CreateAnalysisCommand. Владелец в теле пользователя отсутствует.
3. Analyzer канонизирует URL и проверяет сохранённую пару owner_id/request_id
   **до GitHub**. Существующая запись возвращает сохранённый исход; другой URL
   при том же ID даёт 409 SUBMISSION_CHANGED. Если проверка ещё идёт, второй
   обработчик ограниченно ожидает исход либо возвращает 409 SUBMISSION_PENDING
   для безопасного повтора с тем же request_id; проверка заново не запускается.
4. Новая отправка атомарно резервируется в analyzer.submissions до обращения
   к GitHub. Метаданные GitHub подтверждают публичность и постоянный github_id.
   Private/404/подтверждённый
   запрет дают одинаковую ошибку; timeout/rate limit/5xx — временную ошибку.
5. На отправку фиксируются t, окно активности по версии методики (90 дней для новых анализов), default branch/SHA,
   canonical repository и версии правил. Публичность не подтверждена — job нет.
6. При уже доказанном полном совпадении контекста Analyzer может вызвать
   Report.FindReusableReport(ReusableReportQuery(context, FreshnessKey)).
   ReusableReportResult.report содержит сохранённый Report либо отсутствует.
7. Для нового анализа сохраняются submission, Owner и запись queued в
   analyzer.analyses; CreateAnalysisResponse содержит analysis_id и report_id=null.
   Для reused возвращаются ID существующего анализа/отчёта и status=completed.

POST /repositories/validate использует отдельные ValidateRepositoryRequest →
ValidateRepositoryCommand(context, request) → ValidatedRepository. Эта операция
проверяет адрес/доступность и перенос репозитория, но не резервирует job и не
заменяет проверки при CreateAnalysis. Контекст обязателен: Gateway передаёт
cookie в Auth.ResolveContext и использует только проверенный VerifiedContext.
HTTP-адаптер вызывает сценарий `internal/analyzer/application/repository`;
нормализация находится в domain, GitHub-клиент — в adapter/out/github.

Текущая реализация: app/init.go подключает gRPC-клиент Auth через
AUTH_GRPC_TARGET. Таймаут каждого RPC задаётся AUTH_REQUEST_TIMEOUT; соединение
закрывается при завершении API. HTTP trace_id передаётся в gRPC x-request-id.
JSON-контексты из тела и само наличие cookie не устанавливают идентичность:
HTTP-адаптер передаёт токены в Auth.ResolveContext и получает VerifiedContext.
Без cookie возвращается 401 SESSION_REQUIRED; без подтверждённого аккаунта при
предъявленной account cookie — 401 SESSION_EXPIRED. При недоступном Auth —
503 AUTH_UNAVAILABLE, без запроса GitHub и без создания гостя вместо ошибки.
Сценарий Analyzer повторно проверяет наличие и срок VerifiedContext.
Цепочка HTTP → настоящий gRPC Auth → проверка URL покрыта интеграционным тестом.
API запуска использует тот же session.Service и общий Auth-клиент; отдельный
клиент или отдельные настройки Origin для анализа не создаются.

POST /analyses строго декодирует request_id и repository_url, проверяет контекст
и резервирует owner/request_id в submissions до GitHub. Только создавший резерв
обработчик обращается к источнику. Повтор возвращает сохранённый анализ,
сохранённую ошибку проверки либо SUBMISSION_PENDING. Изменение канонического
URL с тем же request_id даёт SUBMISSION_CHANGED. Исходный URL в резерве не
заменяется адресом подтверждённого переноса. Нормализованные метаданные и HEAD
default branch фиксируются до принятия queued; у подтверждённого пустого
репозитория SHA остаётся null. Принятие атомарно добавляет анализ и связывает
его с резервом. Ограниченный контекст отправки не отменяется при отключении
браузера: потеря HTTP-ответа не прерывает уже зарезервированную отправку.
Просроченную отправку может продолжить повтор с тем же request_id: резерв сохраняет исходное t, но меняет ID обработчика, чтобы старый процесс не завершил отправку. При запуске GitHub ID из предварительной проверки сверяется с текущим. Для переиспользования сначала ищется кандидат с тем же окном, затем Git, GitHub и OSV заново подтверждают полный набор данных в пределах бюджета. При неизвестной актуальности создаётся новый анализ.

GET /analyses/{analysis_id} проверяет владельца и читает сохранённые
status/stage/error без GitHub и без изменения состояния. Сохранённый failed
возвращается с HTTP 200 и безопасным сообщением по коду. Ошибка чтения БД
возвращается как HTTP-ошибка и не переводит анализ в failed. Состояния и причины
источников, выборки и ограничения профиля остаются в Snapshot/Report по
существующему контракту; API статуса не подставляет вымышленные данные сбора.
Исполнитель и HTTP чтение отчёта активности подключены в #18491.

Порядок FR-01: trim только U+0020 → пустота → длина в code points → запрещённые
символы/абсолютный HTTPS → хост → userinfo/порт/query/fragment/путь. Проверяется
исходная строка: URL-парсер не исправляет backslash, percent-encoding, пробелы
или лишние сегменты. Снимается один конечный slash, затем один суффикс `.git`.
Нормализованный owner/repository используется для обращения к GitHub REST API.

Публичность требует корректных метаданных с постоянным ID, `private=false`,
публичной visibility (если поле задано) и согласованными html_url/owner/name.
Пустой/fork/archived репозиторий принимается. default_branch может быть null;
commit_sha на предварительной проверке всегда null: ревизия фиксируется при
CreateAnalysis. HTML вместо метаданных и неполный/несогласованный ответ —
временная ошибка проверки. 401/сбой сервисных разрешений также относятся к
сбою проверки, а не отсутствию репозитория.

Автоматические redirects отключены. Разрешён один 301/307 от GitHub API на
`https://api.github.com/repositories/{id}` без порта, credentials, query,
fragment и кодирования пути. ID метаданных назначения должен совпадать с ID
из Location; новый html_url должен оставаться GitHub URL. Переход только на
другое имя без ID, повторный redirect, другой хост или несовпадение ID не
подтверждают перенос. Только после подтверждения выдаётся moved_from.

Из профиля №889: попытка до 15 с, ответ до 5 MiB, не более двух попыток на
запрос. Сетевые ошибки/5xx допускают один повтор через 1 с. Для rate limit
учитываются Retry-After и X-RateLimit-Reset; без указаний ожидание не менее
60 с. Ожидание за пределами оставшегося бюджета не выполняется; возвращается
временная ошибка. Бюджет предварительной проверки по умолчанию 25 с, максимум
25 с и меньше HTTP_WRITE_TIMEOUT; при одном разрешённом переходе не более
четырёх HTTP-попыток. Это самостоятельная предварительная операция, не готовая
реализация общего бюджета будущего pipeline Analyzer.

При подтверждённом переносе репозитория с тем же постоянным GitHub ID фиксируется
Repository с новым canonical_url. submissions сохраняет исходный канонический
запрос для проверки replay, а принятое задание использует подтверждённый адрес.

Переиспользование отчёта требует совпадения Owner, canonical repository,
SHA/refs, точных границ окна, отпечатков всех использованных внешних наборов,
всех версий и параметров объяснения. Хэш полученного ответа или ETag одного
объекта не доказывает неизменность полного изменяемого набора. Совпадения URL/SHA
или TTL недостаточно. При неизвестной актуальности создаётся новый анализ;
новое t означает новое окно. Если подходят несколько отчётов, выбирается первый
по completed_at DESC, затем report_id ASC в лексикографическом порядке.

## Выполнение Analyzer и сохранение

Фоновый исполнитель внутри Analyzer забирает queued-задание короткой транзакцией
с FOR UPDATE SKIP LOCKED и меняет статус на running. После commit выполняется I/O.
Это логика Analyzer; SQL-функций и триггеров в миграциях нет. Реализация
исполнителя — `application/worker`, очередь — `adapter/out/repository`,
безопасный Git — `adapter/out/git`. [Порядок выполнения и текущие границы](analyzer-execution.md).

Допустимые переходы: queued → running/failed; running → completed/failed.
Терминальные состояния неизменяемы. Подтверждённые этапы: collecting_git,
collecting_external, calculating, explaining, saving. Проценты и прогноз
времени отсутствуют.

| Шаг | Вход | Выход и контрактные поля |
|---|---|---|
| Статический сбор Git | Repository, SHA/refs, t/window, профиль | Дерево, достижимая история, безопасные Evidence, SourceState |
| Внешние данные | Тот же repository/window | GitHub активность/CI/настройки, время и полнота каждого SourceState |
| Зависимости | Корневые манифесты npm/Maven/Go | Dependency: ecosystem/package/version/manifest_path/version_source и все origins; общий лимит 20 |
| Проверка уязвимостей | Конкретные версии Dependency | Vulnerability с vulnerability_id, ecosystem/package/version, severity и временем получения; сведения OSV |
| Анализаторы | Сохранённые факты, причины, выборки | 12 MetricInput по activity/documentation/testing/security/ci_cd; raw_value, sample, evidence и ограничения |
| Score | MetricInput и версии методики | Metric.normalized_score, Category, Coverage, overall_score; неизвестность сохраняется как отсутствие/null |
| Находки и рекомендации | Правила, каталог и сохранённые входы метрик | Finding и Recommendation с устойчивыми ID и связями evidence_ids/finding_id. Описание находки содержит понятное наблюдение по входу метрики |
| Объяснение | Допустимые ID вариантов каталога | Explanation: ai/fallback, модель, причина, версии; AI не меняет Score и не создаёт действия |
| Сохранение | Входы и результаты одного анализа | Snapshot, Report, completed и report_id в одной транзакции |

В отчёте `Metric.description` описывает, что измеряет каждый показатель FR-09.
При выдаче ранее сохранённого отчёта Report дополняет отсутствующие описания
и обновляет старые шаблонные тексты находок по сохранённым входам. Оценка
отчёта берётся из сохранённого результата. Отдельный балл по выборке GitHub
Actions в старом отчёте можно восстановить по сохранённым счётчикам.

HTTP-адаптер GigaChat (#18537) получает только отдельную проекцию готовых пар
и допустимых текстов, предварительно отрендеренных каталогом из безопасных
фактов снимка. OAuth и обновление токена выполняются вне анализа.
Перед единственной генерацией проверяются токен, оставшийся срок/HTTP-бюджет
и общий для аккаунта non-blocking слот PostgreSQL; именно адаптер списывает
одну HTTPLLM-попытку непосредственно перед запросом. При отказе весь готовый
набор остаётся short; истечение дочернего AI-контекста не мешает публикации
fallback в ещё действующем job-контексте. Режим/причина/фактическая модель
публикуются существующей транзакцией Complete. Штатный запуск подключает
RecommendationCatalog с вариантами и общим строгим валидатором каталога #18536.
[Граница подключения и настройки](../../project/backend/README.md#подключение-gigachat-18537).

Для FR-13 `Report.sources[]` выдаёт причину, известный охват и `metric_ids` для
общего ограничения области источника. Например, ограничение `git/tree` может
ссылаться на DOC_README, DOC_SUPPORT_SHARE и TEST_PRESENCE одной записью.
Подробности отдельной метрики остаются в `MetricInput`. В ранее сохранённых
отчётах связи могут отсутствовать. GET читает их из сохранённого отчёта.

Git читается без исполнения кода, сборки, тестов, hooks и установки зависимостей.
Secret scan не сохраняет значение секрета: только тип, путь и ревизию.
Maven/Go/npm профили ограничены правилами №889; неподдерживаемые или неполные
источники отражаются partial/unavailable/not_applicable с причиной.

### Сбор зависимостей и OSV

Analyzer получает Dependency с полями ecosystem, package, version, manifest_path,
version_source; origins сохраняет все основания одной зависимости.
[Типы и назначение полей](../fields/common.md#dependency).

| Профиль | Идентификатор и источник версии |
|---|---|
| npm | package.json + package-lock v2/v3; package, точная версия lock; ecosystem=`npm` |
| Maven | корневой project/dependencies, локальные properties/dependencyManagement; groupId:artifactId, конкретная декларация; ecosystem=`Maven` |
| Go | корневой require без indirect, конкретная версия декларации, включая pseudo/pre-release; ecosystem=`Go` |

Пример запроса к OSV для конкретной версии зависимости:

```json
{"package":{"ecosystem":"Maven","name":"junit:junit"},"version":"4.13.2"}
```

Дедупликация зависимостей — по `(ecosystem, package, version)`, находок — по
`(vulnerability_id, ecosystem, package, version)`. Общий лимит 20 зависимостей
на объединение трёх профилей, OSV — до 40 HTTP-попыток включая страницы/повторы.
Maven parent/BOM/profiles, Gradle/multi-module; Go replace/exclude/go.work;
неразрешённые версии и неподдерживаемые npm-ссылки отражаются причиной partial/N/A.
go.sum не определяет список версий. Не запускаются Maven/Go/npm-команды.

### Полнота настройки SAST

SEC_SAST распознаёт CodeQL/Semgrep и раскрывает локальные reusable workflows
и composite actions на закреплённом SHA. Внешние вызовы не загружаются;
нераскрытые ссылки, скрипты, ошибки и лимиты дают partial с причиной.
Найденные evidence сохраняют путь, ревизию и цепочку локальных вызовов;
при неполноте значение и балл остаются неизвестными.
[Алгоритм, ограничения и коды причин](sast-configuration.md).

### Метрики CI/CD

Analyzer определяет `CI_PRESENT` по обычным файлам закреплённого Git-дерева.
Поддерживаются `.github/workflows/*.yml` и `*.yaml`, `.gitlab-ci.yml`,
`Jenkinsfile`, `.circleci/config.yml` и `azure-pipelines.yml`. Полное дерево
позволяет подтвердить наличие или отсутствие конфигурации. При неполном
дереве сохраняются найденные пути, а балл остаётся N/A.

Сборщик GitHub из [№18514](https://ai.nsu.ru/issues/18514) передаёт
`activity.CICollector` нормализованные попытки Actions и число обязательных
status checks из применимых правил основной ветки. У каждого источника свой
статус полноты и время получения. Сборщик указывает время создания run, общее
для всех его попыток, и время завершения каждой попытки, если она завершена.
Требования code review в число status checks не входят. Без подключённого
сборщика история Actions и правила ветки имеют статус `unavailable`.

Для `CI_SUCCESS_RATE` из runs, созданных в окне анализа
(`[t−90 дней, t)` с rhs-mvp-1.2.0, `[t−140 дней, t)` в rhs-mvp-1.1.0),
выбирается попытка с наибольшим номером среди завершённых до `t`.
`success` входит в числитель и знаменатель. `failure`, `timed_out`,
`action_required`, `startup_failure` и `stale` входят в знаменатель.
`cancelled`, `skipped` и `neutral` записываются в счётчики исключений.
При неполной выдаче отчёт показывает долю и отдельный балл по выборке, если есть
запуски, которые можно оценить. В итоговый балл CI/CD входит доля за подтверждённое
полное окно. Если подходящих запусков нет или используется только внешняя
система CI, доля остаётся N/A.
С конфигурацией `rhs-mvp-1.2.3` для `CI_REQUIRED_CHECKS` достаточно найти одну
обязательную проверку в правилах основной ветки. Если правила прочитаны
не полностью и проверка пока не подтверждена, Analyzer с токеном смотрит
до трёх открытых PR в основную ветку и до 100 опубликованных проверок
на каждом из них. GitHub GraphQL возвращает признак
`isRequired` для проверок коммита PR. При подтверждении отчёт даёт 100 баллов,
сохраняет статус частичных данных, ссылку на PR и SHA его коммита.
Запросы входят в общий лимит GitHub. Ноль возможен только после полного чтения
правил. Начиная с `rhs-mvp-1.2.4`, если GitHub подтвердил защиту основной
ветки, а настройки обязательных проверок закрыты, метрика получает 100 баллов
за защиту ветки. В снимке сохраняется время подтверждения. Отчёт показывает
основание оценки и статус частичных данных. Сведения об обязательных
CI-проверках остаются неизвестными, поэтому их исходное значение — `null`.
Если защита ветки и обязательная проверка не подтверждены, метрика остаётся N/A.
Снимки с прежней конфигурацией сохраняют прежний расчёт.

В снимке остаются сырая доля, счётчики, полнота и до десяти оснований на
метрику. Analyzer рассчитывает балл CI/CD из сохранённых входов с весами
0,40, 0,40 и 0,20 по [методике №909](https://ai.nsu.ru/documents/909).
Метрики N/A остаются в покрытии, а веса при расчёте балла распределяются
между доступными метриками.

### Снимок и публикация результата

Snapshot сохраняет Owner, repository с зафиксированным SHA, t/window, объявленные
refs, versions, sources со временем/охватом/причиной, 12 нормализованных MetricInput,
безопасные evidence, dependencies и полученные сведения OSV в vulnerabilities.
Повторный численный расчёт использует снимок без новых запросов к источникам.
Сборка входов реализована в `application/snapshot`: [правила и подключение](analyzer-inputs.md).
Исходные строки секретов, произвольные README/комментарии и токены не сохраняются.
Report ссылается на тот же snapshot_id/analysis_id и копирует относящиеся
к результату данные: категории,
оценки, находки, рекомендации, объяснение. Публичный Report не содержит Owner,
токены или исходные строки секретов.

Analyzer записывает snapshot в схему analyzer и report в схему report, затем
completed — одной транзакцией общей PostgreSQL. RPC записи отчёта в ReportService
не объявлен: его RPC читают и ищут сохранённые результаты. Проверка владельца,
согласованности данных и запрет дальнейшего изменения выполняются сервисами.
При ошибке сохранения completed не публикуется. Терминальный сбой даёт failed
с ApiError; независимый недоступный источник может дать сохранённый partial-отчёт.

## Статус, отчёт и история

```mermaid
sequenceDiagram
    participant Frontend
    participant ApiGateway as API Gateway
    participant AuthService as Auth Service
    participant Analyzer
    participant ReportService as Report Service
    Frontend->>ApiGateway: GET /analyses/{analysis_id}
    ApiGateway->>AuthService: ResolveContext(SessionTokens)
    AuthService-->>ApiGateway: VerifiedContext
    ApiGateway->>Analyzer: GetAnalysisQuery(context, analysis_id)
    Analyzer-->>ApiGateway: AnalysisStatus
    ApiGateway-->>Frontend: HTTP JSON AnalysisStatus
    Frontend->>ApiGateway: GET /reports/{report_id}
    ApiGateway->>AuthService: ResolveContext(SessionTokens)
    AuthService-->>ApiGateway: VerifiedContext
    ApiGateway->>ReportService: GetReportQuery(context, report_id)
    ReportService-->>ApiGateway: Report
    ApiGateway-->>Frontend: HTTP JSON Report
```

AnalysisStatus содержит queued/running/completed/failed, подтверждённый stage
либо его отсутствие, времена, report_id и ошибку. Процентов готовности нет.
Frontend опрашивает статус через 5 секунд после предыдущего запроса, ждёт ответ
не более 15 секунд и приостанавливает опрос скрытой вкладки. completed ведёт
к чтению report_id. Чтение failed возвращает 200 с сохранённым состоянием;
транспортная ошибка чтения не меняет job.

История: GET /reports?cursor=... → ListReportsQuery(context, cursor) →
Report.ListReports → HistoryPage(items, next_cursor). Требуется account.
Первое чтение фиксирует набор report IDs в history_views/history_view_items,
Report выдаёт до 20 ReportSummary в порядке completed_at DESC/report_id ASC.
Следующие страницы используют тот же набор; обновление начинает новый просмотр.

Статус, отчёт и история читают сохранённое состояние. Они не запускают job,
не обновляют t и не обращаются за повторным анализом к Git/GitHub/OSV/AI.
Ошибки gRPC преобразуются Gateway в ErrorEnvelope по
[общей таблице](../errors.md); trace_id диагностический,
request_id относится только к исходной отправке анализа.

