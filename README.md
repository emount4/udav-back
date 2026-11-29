# УДАВ — бэкенд

Go-бэкенд УДАВа, сборника сетевых мини-игр для друзей. Игроки присоединяются по шестисимвольному коду. В «Тряси» участвуют от двух до четырёх игроков, «Реакция» и «Память» рассчитаны на двоих. API сохраняет итог дружеского матча в PostgreSQL.

## Запуск

Для стенда скопируйте `.env.example` в `.env`. Для гостевого входа задайте случайный `TOKEN_SIGNING_KEY` длиной от 32 байт, `AUTH_GUEST_RATING=1000`, `AUTH_ACCESS_TTL=15m` и `AUTH_SESSION_TTL=720h`. Запускайте один экземпляр API. Compose применяет миграции перед запуском.

Для телефона нужен доступный HTTPS-адрес без пути в `EXPO_PUBLIC_API_URL` и прокси с WebSocket Upgrade. Добавьте Origin API для Android и Origin веб-приложения в `ALLOWED_ORIGINS`. Compose публикует HTTP. Проверка запуска — `GET /health/ready` → `204`, `POST /v1/auth/guest` → `201`. [Настройка клиентов и приёмка](api/frontend-integration-plan.md)

## Основные команды

Выполняйте из корня проекта.

| Действие | Команда |
| --- | --- |
| Запустить игровой API и PostgreSQL | `docker compose up --build --wait api` |
| Запустить весь стек с локальным S3 | `docker compose up --build --wait` |
| Посмотреть статус контейнеров | `docker compose ps` |
| Следить за логами API | `docker compose logs -f api` |
| Остановить контейнеры | `docker compose down` |

[REST API](api/openapi.yaml) · [WebSocket-события](api/asyncapi.yaml) · [Правила и возврат в матч](api/realtime.md) · [Аудит совместимости](API_COMPATIBILITY.md)
