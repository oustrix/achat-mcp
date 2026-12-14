# achat-mcp — дизайн и план

MCP-сервер на Go, который **только читает** треды и сообщения из мессенджера
eXpress (инсталляция А-Чат, CTS-хост `cts1.achat24.ru`). Транспорт MCP — stdio.

## 1. Суть

Пишем свой чистый Go-код. Референс протокола и крипты — неофициальный TS-клиент
**express-cli** (НЕ зависимость, а спека):

    git clone --depth 1 https://github.com/IH8E/express-cli

Главный источник истины — `AGENTS.md` в корне этого репо (прочитать целиком).
Ключевые файлы-референсы:
- `src/auth/{keys,apigw-signer,qr-login,token-refresh}.ts` — ключи, подпись, QR-логин
- `src/api/decrypt.ts` — расшифровка сообщений (ядро)
- `src/api/{messages-read,history,chats,resolve,ws-request,websocket}.ts` — чтение
- `src/config/store.ts`, `src/config/loader.ts` — хранение и вывод хостов
- `src/mcp/server.ts` — набор MCP-инструментов и форма нормализованного сообщения

## 2. Что уже выяснено (важно, экономит время)

**Авторизация — выбран QR-логин в Go.** Почему не альтернативы:
- **Авто-чтение кредов из десктопного клиента невозможно.** Проверено: десктоп
  (Electron, каталог `~/Library/Application Support/<клиент>`) НЕ хранит cts-приватный ключ на
  диске нигде (ни IndexedDB leveldb inline, ни blob-файлы, ни Local Storage). Есть
  только публичные key_id/algo. Токен есть (в Cookies/blob), но без cts-ключа
  расшифровать сообщения нельзя. Локальный кэш десктопа — лишь ~7 последних
  сообщений, не история.
- **BotX (официальный бот-API eXpress) не подходит:** push-центричный API для ботов,
  REST-эндпоинта для чтения истории/тредов пользователя нет.
- **Ручной импорт из веб-клиента** (как `import-cts`+`import` в CLI) — рабочий, но
  требует DevTools и ручного переимпорта токена. Оставлен как запасной путь.

### КРИТИЧЕСКОЕ ПРАВИЛО БЕЗОПАСНОСТИ
В eXpress **один общий cts-ключ на аккаунт** (синхронизируется между телефоном/
десктопом/вебом). **Никогда не чеканить (не постить в KDC) новый cts-ключ, если у
аккаунта он уже есть** — это вытеснит общий ключ и СЛОМАЕТ расшифровку на всех
устройствах и у собеседников. QR-handshake отдаёт готовый общий ключ в
`registration_data` (поля `cts_priv_key_body` + `cts_pub_key_id`) — его и
переиспользуем.

**Реализовано строже референса:** `internal/auth` НИКОГДА не создаёт и не
публикует cts-ключ (и rts-ключ тоже — телефон отдаёт и его, значит он общий).
Если в `registration_data` нет обоих ключей — `ErrNoSharedKeys` до любых
подтверждений и записей в KDC. (Guard референса `fetchCurrentAccountCtsKey`
небезопасен: при сетевой ошибке он возвращает `null`, и CLI минтит новый ключ.)

Ещё: **одно WS-соединение на key_id** — сервер убивает старый сокет при новом с тем
же key_id. Поэтому читаем короткими одноразовыми соединениями (как `ws-request.ts`),
а не держим постоянную сессию. NB: проверить вживую, не выбивает ли наш сокет
десктоп (общий key_id у устройств) — если да, читать при закрытом десктопе.

## 3. Архитектура протокола (кратко)

- **Два сервера:** CTS (основной, Bearer-токен, WebSocket) и ETS/apigw
  (ed25519-подпись, только для auth-активации; адрес = `ets.<domain>` от CTS-хоста).
- **WebSocket:** `wss://<cts-host>/socket/user/websocket?vsn=1.0.0` — протокол
  Phoenix (`authenticate` → `chat_list`/`chat_info`/`events_history`; heartbeat 25с).
  URL несёт `key_id=<cts key_id>`.
- **История** — WS-событие `events_history` (от НОВЫХ к старым; `limit` считает ВСЕ
  события, включая вступления/выходы → сортировать хронологически самому).
- **Чаты** — `chat_list` (WS), детали — `chat_info` (WS; REST `open_chats_list`
  отдаёт `[]`, не использовать). **Треды** — `thread_list`/`thread_info`; тред =
  чат-подобная сущность со своим `thread_id`, читается тем же `events_history`.
- **Поведение ключей:** push `message_new` приходит с `key:null` (на пуш надо
  дотягивать `events_history`); `events_history` фильтрует `keys[]` по key_id
  подключения и подменяет `key.key_id` на key_id подключения.

## 4. Крипта (всё переносится в Go штатно)

- **Ключ сообщения:** `nacl.box` (Curve25519 + XSalsa20-Poly1305) →
  `golang.org/x/crypto/nacl/box`. Раскладка: `base64(nonce(24) ‖ ciphertext)`,
  открывается публичным ключом отправителя + нашим cts-приватником.
- **Тело:** XChaCha20-Poly1305 IETF → `golang.org/x/crypto/chacha20poly1305` (`NewX`).
  Раскладка: `base64(nonce(24) ‖ ciphertext)`.
  **AAD ОБЯЗАТЕЛЕН** и равен строке `"<group_chat_id>:<sync_id>"` — без него
  расшифровка не проходит (это была их главная ошибка).
- **Подпись запросов (ETS/QR):** Ed25519 по строке вида HTTP-signature
  (`crypto/ed25519`). См. `apigw-signer.ts`: строки `(request-target)`, `(created)`,
  `express-request-nonce`, `digest: SHA-256=...`; подпись над этим текстом.
- **registration_data:** `nacl.secretbox` 32-байтным `registration_key` из QR.
- **encrypted_rts_token:** `nacl.box` серверным pubkey + нашим rts-приватником.

Пример схемы plaintext тела (snake_case): `{type:"text", msg_id, from:<huid>,
timestamp:<ISO8601>, group_chat_id, body:<text>, ...}`. `bodyAstTree` клиент строит
сам, в теле его нет.

## 5. Форма нормализованного сообщения (из `src/mcp/server.ts`)

    {
      sync_id, chat, time (UTC ISO), local_time,
      sender (ФИО), sender_huid, own,
      message (текст; @{mention:huid} переписан в @Имя),
      reply_to?, thread_started?, thread_replies?, reactions?
    }

ФИО резолвятся через REST `POST /api/v1/phonebook/cts_profiles/query` + кэш по huid;
для DM вместо "personal chat" подставляется ФИО собеседника.

## 6. Объём первой версии

**Делаем** (все инструменты с `readOnlyHint`):
- `chats_list` — список чатов (DM/группы/каналы) с именами
- `chats_find` — поиск чата по имени → chat_id
- `messages_list` — история чата (расшифрованная), пагинация назад
  (`before_message_id`), фильтр `since`, `limit`, хронологический порядок
- `thread_read` — чтение треда по message_id корневого сообщения
- `status` — проверка авторизации
- `my_messages` — свои сообщения за период (не больше 30 дней) по всем чатам и тредам или в одном чате; тихие чаты пропускаются по `last_event_inserted_at`, до 10 страниц по 200 событий на чат

**НЕ делаем в v1** (будущие этапы): любую отправку/запись, живой поток
(`wait_for_messages`), вложения (их расшифровка требует libsodium secretstream —
на текст не влияет), TUI, CLI-обвязку.

## 7. Тезисный план реализации (по слайсам, TDD)

Модуль: `github.com/oustrix/achat-mcp`. Раскладка:
`cmd/achat-mcp`, `internal/{crypto,config,auth,ws,express,mcp}`.

- **S0. Каркас + этот DESIGN.md.** (go.mod и дерево каталогов уже созданы.)
- **S1. Крипта (tests-first).** `internal/crypto`: unbox ключа (`nacl/box`), тело
  XChaCha20-Poly1305 IETF с AAD, ed25519-подпись по строке, secretbox, box.
  Тесты — свои векторы: round-trip; проверка, что без/с неверным AAD не
  расшифровывается; длины nonce/ключей.
- **S2. Конфиг + стор ключей.** `internal/config`: по умолчанию host=`cts1.achat24.ru`,
  `platformPackageId=com.pyligrim.alphach` (env `ACHAT_*` переопределяет),
  `ets_host`=`ets.<domain>` выводится из CTS-хоста. Хранение
  токена + ключей (signing/rts/cts, server pubkey) в JSON с правами `0600`.
  Даёт основу для `status`.
- **S3. QR-логин.** `internal/auth`: `buildQrMaterial` → long-poll ETS
  (`/api/v1/authentication/qr/mobile_to_web/request`, подпись `signQrRequest`) →
  6 шагов (`register_confirm/qr` на ETS и CTS; `ad_integration/token`; регистрация
  ed25519 в KDC + `kdc/start`; apigw activation). **cts/rts-ключи — только из
  QR, никогда не минтим.** Запуск: `achat-mcp login`. QR печатать в stderr (stdout держать чистым для MCP).
- **S4. WS-клиент (Phoenix).** `internal/ws`: одноразовое соединение
  (authenticate + heartbeat), запросы `events_history`, `chat_list`, `chat_info`,
  `thread_list`, `thread_info`. Готовый пакет WS — напр. `nhooyr/websocket` или
  `gorilla/websocket`.
- **S5. Логика чтения.** `internal/express`: нарезка истории (хронология,
  `before_message_id`, `since` как ISO/`YYYY-MM-DD`=локальная полночь, `limit`
  считает все события), список чатов с ФИО, resolve чата по имени, кэш профилей,
  переписывание `@{mention}`, нормализатор (форма §5). Тесты на нарезку — свои
  векторы (порядок событий, границы окна, has_more).
- **S6. MCP-сервер (stdio).** ✅ `achat-mcp serve`, SDK `modelcontextprotocol/go-sdk`; стартует и без входа (клиент собирается лениво).
  Исходный план: `internal/mcp` + `cmd/achat-mcp`: один инструмент =
  одна функция, `readOnlyHint`, чистый stdout (логи только в stderr). Инструменты
  из §6. SDK: `github.com/modelcontextprotocol/go-sdk` (или ручной JSON-RPC stdio).

## 8. Прочее / договорённости

- В репозитории не должно быть корпоративной информации. Разрешённые владельцем
  исключения: имя проекта `achat`, CTS-хост и platform package id (зашиты как
  значения по умолчанию). Остальное (внутренний git, пути, названия компании) —
  не коммитить.
- Тесты: по скиллу `go-tests` — Ginkgo v2 + Gomega, внешний `_test`-пакет, без
  table-driven/testify. Для крипты и нарезки истории — обязательны.
- Чистый stdout для MCP (иначе ломается протокол) — все логи в stderr.

## 9. Открытые вопросы к проверке при реализации

- Не выбивает ли наш WS-сокет десктоп (общий cts key_id)? Если да — читать при
  закрытом десктопе, либо исследовать отдельный key_id для чтения (осторожно).
- Срок жизни токена и нужен ли свой `token-refresh` (QR даёт свою пару
  access+refresh, обновление безопасно — это НАШЕ устройство, не десктоп).
- Точная форма `thread_list`/`thread_info` и откуда брать `thread_replies`.
