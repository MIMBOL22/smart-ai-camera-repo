# Frigate — quick start (Ubuntu)

Чистая Ubuntu 22.04/24.04. Замените в первой строке IP камеры, логин и пароль на свои и вставьте весь блок в терминал. Frigate откроется на **80-м порту без TLS**: `http://<IP-сервера>/` (первый запуск 1–3 минуты, пока скачиваются образ и модели).

```bash
export CAMERA_HOST='192.168.1.50' CAMERA_USER='admin' CAMERA_PASSWORD='password'
sudo apt-get update -qq && sudo apt-get install -y -qq git curl python3 ca-certificates && curl -fsSL https://get.docker.com | sudo sh
git clone --depth 1 https://github.com/MIMBOL22/smart-ai-camera-repo.git ~/smart-ai-camera
cd ~/smart-ai-camera/frigate && mkdir -p config patches && cp config/config.example.yml config/config.yml
python3 - <<'PY'
import os, pathlib
p = pathlib.Path("config/config.yml")
s = pathlib.Path("config/config.example.yml").read_text()
s = s.replace("192.168.0.25", os.environ["CAMERA_HOST"])
s = s.replace("CAMERA_USER", os.environ["CAMERA_USER"])
s = s.replace("CAMERA_PASSWORD", os.environ["CAMERA_PASSWORD"])
p.write_text(s)
PY
chmod 600 config/config.yml
case "$(uname -m)" in aarch64|arm64) IMG=ghcr.io/blakeblackshear/frigate:stable-standard-arm64 ;; *) IMG=ghcr.io/blakeblackshear/frigate:stable-standard ;; esac
sudo FRIGATE_IMAGE="$IMG" FRIGATE_HTTP_PORT=80 docker compose up -d
echo "Frigate: http://$(hostname -I | awk '{print $1}')/"
```

Подробная настройка (зоны/маски, PTZ, дообучение `цвет`/`кузов`, Semantic Search) — в [`frigate/SETUP.md`](frigate/SETUP.md).
