# Развертывание стенда на виртуальной машине

Пошаговый чек-лист публикации стенда CashCraft (db + ledger + gateway) на любой
виртуальной машине.

## Минимальные требования

- Linux (Ubuntu 22.04+ или другой актуальный дистрибутив)
- 2 vCPU, 2 ГБ RAM
- 1 публичный IP

## 1. Подключение по SSH

```bash
ssh root@<VM_IP>
```

## 2. Установка Docker + Compose-плагина (Ubuntu)

```bash
sudo apt update && sudo apt -y upgrade
sudo apt -y install docker.io docker-compose-plugin
sudo usermod -aG docker $USER # опционально, чтобы запускать без sudo
```

Проверка: `docker --version` и `docker compose version`.

## 3. Клонирование репозитория и подготовка окружения

```bash
git clone git@github.com:s1mplylovely/cashcraft.git cashcraft && cd cashcraft
cp .env.example .env # заполните переменные (DATABASE_URL, LEDGER_ADDR=ledger:50051 и т.д.)
```

## 4. Открытие порта в фаерволе (если включен UFW)

```bash
sudo ufw allow 8080/tcp
```

> Наружу публикуется только HTTP-порт Gateway (`8080`). gRPC-порт Ledger
> (`50051`) доступен лишь внутри сети compose и во фаерволе не открывается.

## 5. Применение миграций к базе данных

База поднимается в compose; порт `5432` проброшен на `localhost`, поэтому goose запускается с хоста.

```bash
docker compose up -d db
# дождитесь готовности БД:
docker compose ps # у db статус (healthy)
# затем примените миграции:
make migrate-up
```

## 6. Запуск сервисов

```bash
docker compose up -d ledger gateway
docker compose ps # ledger - up, gateway - healthy
docker compose logs -f gateway # логи при необходимости
```

## 7. Проверка извне

```bash
curl http://<VM_IP>:8080/ping # {"status":"pong"}
curl http://<VM_IP>:8080/api/transactions # [] или список транзакций
```

## Остановка

```bash
docker compose down # остановить
docker compose down -v # + удалить данные БД (том pgdata)
```
