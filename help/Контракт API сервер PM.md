# API-контракт: Project Manager → Сервер Рапортов

Версия: 1.0 (черновик для согласования)
Назначение: отдача справочных данных (контрагенты, договоры, этапы) с сервера Project Manager на сервер Рапортов для сопоставления рапортов сотрудников с проектами.

## Общие положения

- Протокол: HTTP/1.1 (внутри корпоративной сети).
- Формат: JSON (UTF-8), Content-Type: application/json.
- Авторизация: сервисный пользователь (логин/пароль → токен), роль api.
- Базовый URL: http://host:port/api
- Методы: только GET (чтение). Данные отдаются «как есть» на текущий момент.
- Пагинация: limit / offset (опционально, по умолчанию limit=100, максимум 1000).
- Инкрементальная синхронизация: параметр updated_since (ISO-дата) к существующим эндпоинтам — опционально.

## Авторизация

### 1. Получение токена

POST /api/auth/token
Content-Type: application/json

Тело запроса:
{
  "username": "service_reports",
  "password": "***"
}

Ответ 200:
{
  "token": "eyJhbGciOi...",
  "expires_at": "2026-12-23T10:00:00Z"
}

Ошибки:
- 401 — неверные учётные данные.
- 403 — пользователь не активен / не имеет доступа к API.

### 2. Передача токена

Во всех последующих запросах:
Authorization: Bearer <token>

Токен живёт до перезапуска. При истечении — повторный POST /api/auth/token.

## Сущности

### 1. Контрагенты

GET /api/counterparties

Параметры:
- limit, offset — пагинация (по умолчанию limit=100, максимум 1000).
- updated_since — ISO-дата (2026-12-01T00:00:00Z), опционально (для инкрементальной синхронизации).

Ответ 200:
{
  "items": [
    {
      "id": "0380",
      "name": "АО \"ЕХС3-2\"",
      "short_name": "ЕХС3-2",
      "partner": "",
      "address_legal": "...",
      "address_actual": "...",
      "updated_at": "2026-12-01T10:00:00Z"
    }
  ],
  "total": 1,
  "limit": 100,
  "offset": 0
}

Поля:
- id — string (4 цифры), ID контрагента
- name — string, полное наименование
- short_name — string, краткое наименование
- partner — string, партнёр (если есть)
- address_legal — string, юр. адрес
- address_actual — string, факт. адрес
- updated_at — ISO 8601, дата последнего изменения

### 2. Договоры

GET /api/contracts

Параметры:
- limit, offset
- updated_since — ISO-дата, опционально.
- status — фильтр по коду статуса (опционально, можно несколько через запятую).
- counterparty_id — фильтр по контрагенту (опционально).

Ответ 200:
{
  "items": [
    {
      "id": "6666",
      "contract_number": "1212",
      "contract_date": "2027-01-01",
      "work_name": "Реконструкция СЖА",
      "short_name": "Реконструкция СЖА",
      "counterparty_id": "0380",
      "status_code": 1,
      "status_name": "В работе",
      "contract_type": "contract",
      "responsible_person": "Иванов И.И.",
      "responsible_user_id": 5,
      "updated_at": "2026-12-01T10:00:00Z"
    }
  ],
  "total": 1,
  "limit": 100,
  "offset": 0
}

Поля:
- id — string, ID договора (формат NNNN-AA или NNNN)
- contract_number — string, номер договора
- contract_date — date (YYYY-MM-DD), дата договора
- work_name — string, наименование работ
- short_name — string, краткое имя
- counterparty_id — string, ID контрагента
- status_code — int, код статуса
- status_name — string, название статуса
- contract_type — string, тип договора (Подряд/Поставка/Сервис/Остальное)
- responsible_person — string, ответственное лицо (текстом)
- responsible_user_id — *int, ID ответственного пользователя (если назначен)
- updated_at — ISO 8601, дата последнего изменения

### 3. Этапы

GET /api/stages

Параметры:
- limit, offset
- updated_since — ISO-дата, опционально.
- contract_id — фильтр по договору (опционально).
- status — фильтр по коду статуса этапа (опционально).

Ответ 200:
{
  "items": [
    {
      "guid": "a1b2c3d4-...",
      "contract_id": "6666",
      "row_order": 1,
      "stage_number": "1.1",
      "name": "Монтаж оборудования",
      "status_code": 1,
      "status_name": "В работе",
      "work_kind": "СМР",
      "responsible_person": "Иванов И.И.",
      "close_date_plan": "2026-12-31",
      "start_date_plan": "2026-12-01",
      "updated_at": "2026-12-01T10:00:00Z"
    }
  ],
  "total": 1,
  "limit": 100,
  "offset": 0
}

Поля:
- guid — string (UUID), уникальный ID этапа
- contract_id — string, ID договора
- row_order — int, порядок отображения
- stage_number — string, номер этапа (строка, может быть 1.1)
- name — string, наименование этапа
- status_code — int, код статуса
- status_name — string, название статуса
- work_kind — string, вид работ (текст)
- responsible_person — string, ответственный (текстом)
- close_date_plan — date (YYYY-MM-DD), плановая дата закрытия
- start_date_plan — date (YYYY-MM-DD), плановая дата старта
- updated_at — ISO 8601, дата последнего изменения

Поля cost, closed_by_acts, closed_by_acts_manual — НЕ отдаются (коммерческая тайна).

## Ошибки

Все ошибки — в едином формате:

{
  "error": {
    "code": "NOT_FOUND",
    "message": "Contract not found"
  }
}

HTTP-коды:
- 400 — BAD_REQUEST, неверные параметры
- 401 — UNAUTHORIZED, нет токена / токен истёк
- 403 — FORBIDDEN, нет доступа
- 404 — NOT_FOUND, сущность не найдена
- 500 — INTERNAL_ERROR, внутренняя ошибка

## Примеры запросов

Полная выгрузка:
GET /api/counterparties?limit=100&offset=0
GET /api/contracts?limit=100&offset=0
GET /api/stages?limit=100&offset=0

Инкрементальная синхронизация:
GET /api/counterparties?updated_since=2026-12-01T00:00:00Z
GET /api/contracts?updated_since=2026-12-01T00:00:00Z
GET /api/stages?updated_since=2026-12-01T00:00:00Z

Фильтры:
GET /api/contracts?status=1,2&counterparty_id=0380
GET /api/stages?contract_id=6666

## Примечания

1. Инкрементальная синхронизация: клиент хранит last_sync_at, передаёт updated_since, получает изменённые сущности (updated_at > updated_since), обновляет last_sync_at.
2. Формат дат: ISO 8601 (YYYY-MM-DD для date, YYYY-MM-DDTHH:MM:SSZ для timestamp).
3. Статусы: коды и названия отдаются вместе (status_code + status_name).
4. Сервисный пользователь: роль api (создаётся администратором в Project Manager).
5. Коммерческие поля (cost, closed_by_acts, closed_by_acts_manual) не отдаются.