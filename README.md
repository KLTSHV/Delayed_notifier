# Delayed Notifier

Сервис отложенных уведомлений: API принимает заявку на отправку письма в заданное время, Scheduler забирает “созревшие” записи из Postgres и публикует задания в RabbitMQ, Worker читает задания и отправляет письма через SMTP (MailHog в dev-режиме).

## Компоненты

- **api** (`:8081`) — HTTP API для создания/получения уведомлений.
- **scheduler** — выбирает due-уведомления из БД и кладёт задания в RabbitMQ.
- **worker** — читает очередь RabbitMQ и отправляет письма через SMTP.
- **postgres** — хранение уведомлений.
- **rabbitmq** (`:15672` UI) — очередь задач.
- **mailhog** (`:8025` UI, `:1025` SMTP) — просмотр отправленных писем в dev.
- **ui** (`:3000`) — статическая страница (если используется).

## Требования

- Docker + Docker Compose v2

## Быстрый старт (dev)

1) Поднять инфраструктуру:

```bash
docker compose up -d --build
docker compose ps

	2.	Применить миграции:

docker compose exec -T postgres psql -U app -d app < migrations/001_init.sql

	3.	Проверить, что сервисы живы:

docker compose ps
docker compose logs --tail=200 api
docker compose logs --tail=200 scheduler
docker compose logs --tail=200 worker

Веб-интерфейсы
	•	MailHog (входящие письма): http://localhost:8025
	•	RabbitMQ Management: http://localhost:15672
	•	логин/пароль по умолчанию: guest / guest 
	•	UI: http://localhost:3000

API

Создать уведомление

Важно: API ожидает поля recipient_email, message, send_at.

curl -sS -X POST http://localhost:8081/notify \
  -H 'Content-Type: application/json' \
  -d '{
    "recipient_email": "test@example.com",
    "message": "Test notification",
    "send_at": "2026-01-22T01:10:00+01:00"
  }'

	•	recipient_email — любой email (в dev письма попадут в MailHog).
	•	send_at — RFC3339, например 2026-01-20T01:10:00+01:00.

Получить уведомление по id

curl -sS http://localhost:8081/notify/1

Просмотр в базе

docker compose exec -T postgres psql -U app -d app \
  -c "select id, recipient_email, status, send_at, next_attempt_at, attempt from notifications order by id desc limit 10;"

Как увидеть “получение уведомления”
	1.	Создайте уведомление через API (см. выше) с send_at в ближайшие 1–2 минуты.
	2.	Откройте MailHog: http://localhost:8025
	3.	После наступления времени send_at письмо должно появиться в списке.

Если письма нет:
	•	проверьте логи:

docker compose logs --tail=200 scheduler
docker compose logs --tail=200 worker


	•	убедитесь, что RabbitMQ доступен и healthcheck проходит:

docker compose exec -T rabbitmq rabbitmq-diagnostics -q check_running



Конфигурация (ENV)

Обычно используются:
	•	DATABASE_URL — строка подключения к Postgres
	•	AMQP_URL — строка подключения к RabbitMQ
	•	SMTP_ADDR — адрес SMTP сервера (в dev: mailhog:1025)

Пример (используется в compose):
	•	DATABASE_URL=postgres://app:pass@postgres:5432/app?sslmode=disable
	•	AMQP_URL=amqp://guest:guest@rabbitmq:5672/
	•	SMTP_ADDR=mailhog:1025

Перезапуск с нуля

Полная очистка контейнеров и томов (удалит данные Postgres):

docker compose down -v
docker compose up -d --build
docker compose exec -T postgres psql -U app -d app < migrations/001_init.sql

Частые проблемы

db error / нет таблицы notifications

Проверьте, что миграция применена без ошибок:

docker compose exec -T postgres psql -U app -d app -c "\dt"

Scheduler/Worker падают с amqp dial ... connect: connection refused

Обычно RabbitMQ ещё не успел подняться. Проверьте:

docker compose logs --tail=200 rabbitmq
docker compose ps

И перезапустите сервисы:

docker compose up -d
docker compose restart scheduler worker

