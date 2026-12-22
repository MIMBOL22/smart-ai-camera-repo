# Frigate — установка (Ubuntu)

## Установка docker, git

```bash
sudo apt-get update
sudo apt-get install -y git docker.io docker-compose-v2
sudo systemctl enable --now docker
```

## Установка системы камер Frigate

```bash
git clone https://github.com/MIMBOL22/smart-ai-camera-repo.git
cd smart-ai-camera-repo
python3 install.py    # спросит IP камеры, логин и пароль и сам создаст frigate/config/config.yml
chmod +x start.sh
```

## Запуск Frigate

```bash
./start.sh    # docker compose up -d и ссылки на панель для каждого IP-адреса сервера
```

Frigate откроется на **80-м порту без TLS** — например, `http://192.168.1.122/`. Первый запуск занимает 3–10 минут (скачиваются Docker-образ и модели).

Подробная настройка (зоны/маски, PTZ, обучение `цвет`/`кузов`, Semantic Search) — в [`frigate/SETUP.md`](frigate/SETUP.md).
