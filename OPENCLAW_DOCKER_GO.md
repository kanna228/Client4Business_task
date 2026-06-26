# OpenClaw Docker + Go

Финальная схема проекта:

- Все управление через Go CLI: `openclawd.exe`
- Gateway работает строго в Docker
- Основная модель: `google/gemini-3.5-flash`
- Локальные модели не используются
- Shell-скриптов в проекте нет

## Быстрый старт

```powershell
.\openclawd.exe doctor
.\openclawd.exe up
.\openclawd.exe status
.\openclawd.exe test "Say exactly: GEMINI_OK"
```

## Telegram Access

Telegram настроен как публичный DM-бот: новые пользователи могут писать сразу, без pairing-кода.

В конфиг OpenClaw генерируется:

```json
{
  "dmPolicy": "open",
  "allowFrom": ["*"]
}
```

Команды `pairing` оставлены в CLI только как запасной вариант, если позже нужно будет вернуть ручное подтверждение пользователей.

## Логи и управление

```powershell
.\openclawd.exe logs
.\openclawd.exe restart
.\openclawd.exe down
```

## Где что лежит

- Go code: `cmd/openclawd/main.go`
- Compose: `docker-compose.openclaw.yml`
- OpenClaw state/config: `docker-data/openclaw/`
- Secrets: `.env`

`docker-data/`, `.env` и `openclawd.exe` игнорируются git.

`.\openclawd.exe up` автоматически архивирует `docker-data/workspace/BOOTSTRAP.md`, если OpenClaw создал стартовый bootstrap-файл.

## Про лимиты

Google Gemini direct API и OpenClaw CLI проверены. Если когда-нибудь появится provider rate limit, это будет лимит внешнего API, а не Docker/Go-кода.
