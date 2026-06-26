# OpenClaw Telegram Gateway

Проект поднимает OpenClaw для тестового задания через Docker и Go-управлялку.

Текущая рабочая схема:

- Docker container: `client4business-openclaw-gateway`
- Provider: Google
- Model: `google/gemini-3.5-flash`
- Telegram bot: `@kanna_openclaw_test_bot`
- Config: `docker-data/openclaw/openclaw.json`
- Secrets: `.env`

`.env`, `docker-data/` и `openclawd.exe` добавлены в `.gitignore`.

## Команды

```powershell
.\openclawd.exe doctor
.\openclawd.exe up
.\openclawd.exe status
.\openclawd.exe test "Say exactly: GEMINI_OK"
.\openclawd.exe pairing list
.\openclawd.exe pairing approve CODE
.\openclawd.exe reset-sessions
.\openclawd.exe logs
.\openclawd.exe restart
.\openclawd.exe down
```

## Проверка

```powershell
.\openclawd.exe status
.\openclawd.exe test "Say exactly: GEMINI_OPENCLAW_OK"
docker ps --filter name=client4business-openclaw
```

Ожидаемо:

- Gateway reachable
- Telegram configured/running/connected
- CLI отвечает через OpenClaw
- Docker container healthy

## Telegram Access

Сейчас Telegram настроен как публичный бот для личных сообщений:

```text
dmPolicy: open
allowFrom: ["*"]
```

Новый пользователь может написать боту сразу, без pairing-кода. Это удобно для проверки задания, но любой человек, знающий username бота, сможет тратить лимиты AI-провайдера.

Если нужно вернуть ручное подтверждение доступа, поменяй в генераторе конфига `dmPolicy` на `pairing`, затем выполни:

```powershell
.\openclawd.exe up
```

## Если бот просит BOOTSTRAP.md

Выполни:

```powershell
.\openclawd.exe up
.\openclawd.exe reset-sessions
```

`openclawd.exe up` архивирует стартовый `BOOTSTRAP.md`, чтобы модель не просила его в Telegram.

## Скринкаст

Показать:

1. `.\openclawd.exe status`
2. `docker ps`, где контейнер `client4business-openclaw-gateway` healthy
3. Telegram-личку с ботом: сообщение и ответ ассистента
4. Коротко сказать: OpenClaw поднят через Docker, управление сделано на Go, модель Google Gemini 3.5 Flash, Telegram подключен как публичный DM-бот без pairing.

## Текст сдачи

> Развернул OpenClaw на Windows через Docker. Управление запуском, конфигурацией и проверками сделал через Go CLI `openclawd.exe`. В качестве AI-провайдера использовал Google Gemini `google/gemini-3.5-flash`, ключ хранится в `.env`, Telegram-бот подключен через `channels.telegram` с `dmPolicy: "open"` для публичных личных сообщений. Основная сложность была в настройке provider-конфига OpenClaw и Docker Gateway auth; после настройки Gateway работает как healthy Docker container.
