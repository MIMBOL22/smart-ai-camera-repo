# Смотровая

Простое веб-приложение для просмотра живого видео с IP-камеры и управления её поворотом (PTZ): Go-бэкенд и React/Vite-фронтенд в одном бинарнике. Авторизации нет — рассчитано на доверенную локальную сеть.

Проверено на камере Xiongmai `XM530V200_IPG-X6-WEQ2_8M` (`192.168.0.25`): ONVIF `:8899`, RTSP `:554`, снимки `http://192.168.0.25/webcapture.jpg`.

## Состав репозитория

- `cmd/`, `internal/`, `web/`, `Makefile` — приложение «Смотровая» (живой просмотр и PTZ, порт `8080`).
- `frigate/` — Frigate `0.18.4` в Docker Compose: запись по движению, PTZ через ONVIF, детекция объектов, Semantic Search и дообучаемые атрибуты автомобиля (`цвет`, `кузов`). Пошаговая установка и проверка — [`frigate/SETUP.md`](frigate/SETUP.md); перенос на другой сервер/камеру — раздел 12 там же.
- `docs/` — спецификация и план приложения.

Секреты, записи, модели и датасеты в git не входят (`.env`, `frigate/config/config.yml`, `frigate/storage/`, `frigate/config/model_cache/`, `frigate/datasets/`). Шаблоны — `.env.example` и `frigate/config/config.example.yml`.

## Раскатка на новом сервере и камере

**IP камеры и её логин/пароль у каждого развёртывания свои** — они не зашиты в репозиторий и не должны попадать в git. В шаблонах указаны только примеры (`192.168.0.25`, `CAMERA_USER`, `CAMERA_PASSWORD`); замените их на адрес и учётные данные камеры конкретного объекта.

### 1. Клонирование и требования

```bash
git clone git@github.com:MIMBOL22/smart-ai-camera-repo.git webcam
cd webcam
```

- Docker + `docker compose` (для Frigate), `ffmpeg` (для «Смотровой»), Go 1.22+ и Node.js 20.19+/22.12+ (если собираете на сервере; иначе можно принести готовый бинарник с машины сборки).
- Сетевой доступ сервера к камере: HTTP `:80`, RTSP `:554`, ONVIF `:8899` (порты могут отличаться у другой камеры).
- Порты по умолчанию на сервере: «Смотровая» — `8080`, Frigate UI/API — `5001`, RTSP restream — `8554`, WebRTC — `8555/tcp+udp`.

### 2. Приложение «Смотровая»

```bash
cp .env.example .env
chmod 600 .env
# отредактируйте .env: CAMERA_HOST=<IP камеры на этом объекте>,
# CAMERA_USER=<логин>, CAMERA_PASSWORD=<пароль>, при необходимости порты и режим
make web-deps    # один раз: npm-зависимости
make build       # собрать фронтенд и bin/webcam
./bin/webcam     # откройте http://<сервер>:8080
```

Для сервера без Go/Node соберите на машине разработки `make build-linux-amd64` (или `build-linux-arm64`) и перенесите `bin/webcam-linux-*` как `/opt/webcam/bin/webcam`; юнит systemd — в разделе «Запуск на сервере (systemd)» ниже. `.env` с паролем камеры на сервере должен иметь права `600` и не коммититься.

### 3. Frigate

```bash
cd frigate
mkdir -p config patches
cp config/config.example.yml config/config.yml
chmod 600 config/config.yml
```

В `frigate/config/config.yml` замените **везде** на данные этого объекта (обычно в двух местах):

- в `go2rtc.streams.camera1` — IP камеры и `CAMERA_USER`/`CAMERA_PASSWORD` в RTSP-URL;
- в `cameras.camera1.onvif` — `host` (IP камеры), `user`, `password`.

Также проверьте:

- `TZ` в `frigate/docker-compose.yml` — часовой пояс объекта;
- образ в `docker-compose.yml`: `stable-standard-arm64` для Apple Silicon/arm64, `stable-standard` для x86-сервера;
- при занятых портах хоста поменяйте левые части в `ports` (`5001:5000`, `8554:8554`, `8555:8555/tcp|udp`);
- при необходимости отключите `face_recognition`/`lpr` в `config.yml`, если они не нужны.

Запуск:

```bash
docker compose up -d
# подождите 30–60 с до статуса healthy; первый старт скачивает модели Semantic Search/LPR/face (~550 МБ, 3–5 мин)
docker compose ps --format "{{.Name}} {{.Status}}"
curl -s http://localhost:5001/api/stats
curl -s http://localhost:5001/api/camera1/ptz/info
```

Если на сервере нет интернета для первого старта, скопируйте `frigate/config/model_cache/` с рабочей машины (в git не входит). Если меняли `docker-compose.yml`/`config.yml`, применяйте `docker compose up -d` / `docker compose restart frigate`.

**Подстройка под конкретную камеру и ракурс:**

- Откройте Live-вид `camera1` и проверьте PTZ-кнопки (камера физически поворачивается). `/api/camera1/ptz/info` должен вернуть `pt`, `zoom`, `pt-r`, `zoom-r`, `zoom-a`, `focus`.
- Зона `motion_area` и маска `timestamp` в `config.yml` заданы под текущий ракурс. На новом объекте поправьте координаты под свой кадр в UI (`Settings → Camera configuration → Masks / Zones`) или в YAML; без этого события/снапшоты могут не создаваться или часы будут считаться движением.
- Запись включается по движению (`record.motion.days: 7`, `continuous.days: 0`), аудио отключено (`preset-record-generic`) — это сделано из-за битого AAC у камеры и проблем воспроизведения в браузере.

### 4. Атрибуты автомобиля (`цвет`, `кузов`) и Semantic Search

- Semantic Search (`jinav1/small`, CPU) включается в `config.yml` и после первого скачивания модели работает без интернета; запросы текстового поиска — на английском (`red car`, `person`, `dog`).
- Классификаторы `цвет` и `кузов` в репозиторий не входят (обученные модели лежат локально в `config/model_cache/`, датасеты — в `datasets/` и `storage/clips/`). На новом месте снимите свои примеры с новой камеры и обучите модели по разделу 7 [`frigate/SETUP.md`](frigate/SETUP.md) через UI `Classification` или `POST /api/classification/<имя>/train`. Если классификация не нужна — уберите блок `classification.custom` из `config.yml`.
- Подробные шаги, проверки и изолированный тестовый прогон — в [`frigate/SETUP.md`](frigate/SETUP.md) (разделы 5–12).

### 5. Что не коммитить

`.env` (пароль камеры для «Смотровой»), `frigate/config/config.yml` (пароли ONVIF/RTSP), `frigate/storage/` (записи и БД), `frigate/config/model_cache/` (модели), `frigate/datasets/` (вырезки машин с объекта) — всё это уже в `.gitignore`. На каждом сервере свои `.env` и `frigate/config/config.yml`.

## Возможности

- **Живое видео**: RTSP (HEVC) → `ffmpeg` → MJPEG, ~10 кадров/с, ширина 960 px.
- **Автоматический резерв**: если RTSP не поднялся за 8 секунд, упал или камера перезагружается — поток переключается на снимки `webcapture.jpg` (~6 кадров/с). Когда все зрители уходят, конвейер останавливается; следующий зритель снова пробует RTSP.
- **PTZ**: 8 направлений, зум, «Домой», «Стоп»; удержание мышью/пальцем, клавиатура (`стрелки`, `+`/`−`, `H`, `Пробел`). Watchdog на бэкенде останавливает камеру, если браузер перестал продлевать удержание.
- **Один бинарник**: собранный React-фронтенд встроен в Go-бинарник через `embed`.
- **Статус**: `GET /api/status` — модель, прошивка, серийный номер, режим и fps потока, число зрителей, позиция PTZ (если камера её отдаёт), текст ошибки.
- **Без внешних CDN и UI-библиотек**: системные serif/sans + self-hosted JetBrains Mono; интерфейс в стиле `china-frontend`.

## Требования

- Go **1.22+** (проверено на 1.26).
- Node.js **20.19+ / 22.12+** и npm (проверено на Node 26, npm 11) — только для сборки фронтенда.
- `ffmpeg` в `PATH` — только для RTSP-режима. Для `VIDEO_MODE=snapshot` не нужен.
- Сетевой доступ с сервера к камере: HTTP `:80` (снимки), RTSP `:554`, ONVIF `:8899`.

## Быстрый старт

```bash
cp .env.example .env
# откройте .env и заполните CAMERA_HOST (IP камеры), CAMERA_USER и CAMERA_PASSWORD
chmod 600 .env

make web-deps      # один раз: установить npm-зависимости
make build         # собрать фронтенд и бинарник bin/webcam
./bin/webcam       # читает .env из текущей папки
```

Откройте `http://<адрес-сервера>:8080`. Для локальной проверки — `http://localhost:8080`.

Если `ffmpeg` не установлен, запускайте с `VIDEO_MODE=snapshot` — видео будет из снимков камеры.

## Конфигурация

Переменные окружения имеют приоритет над `.env`. Обязательны только `CAMERA_USER` и `CAMERA_PASSWORD`.

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `WEBCAM_HTTP_ADDR` | `:8080` | адрес HTTP-сервера |
| `CAMERA_HOST` | `192.168.0.25` | IP или имя камеры |
| `CAMERA_ONVIF_PORT` | `8899` | порт ONVIF |
| `CAMERA_RTSP_PORT` | `554` | порт RTSP (для URL по умолчанию) |
| `CAMERA_USER` | — | логин камеры |
| `CAMERA_PASSWORD` | — | пароль камеры |
| `CAMERA_RTSP_URL` | пусто | явный RTSP-URL; если пуст — берётся из ONVIF `GetStreamUri` |
| `VIDEO_MODE` | `auto` | `auto` (RTSP → снимки), `rtsp` (только RTSP с перезапуском), `snapshot` (только снимки) |
| `RTSP_FALLBACK_AFTER` | `8s` | сколько ждать первый кадр RTSP в `auto` |
| `STREAM_FPS` | `10` | частота кадров RTSP → MJPEG (1–15) |
| `STREAM_WIDTH` | `960` | ширина кадра RTSP → MJPEG (640–1920, чётная) |
| `STREAM_JPEG_QUALITY` | `10` | `ffmpeg -q:v` для MJPEG (2–31, меньше — лучше) |
| `SNAPSHOT_FPS` | `6` | частота опроса снимков (1–8) |
| `STREAM_IDLE_TIMEOUT` | `10s` | через сколько без зрителей останавливать источник |
| `PTZ_MOVE_TTL` | `1500ms` | через сколько без продления удержания watchdog шлёт `Stop` |

Секреты не попадают в код, логи, статус и сообщения об ошибках: URL и текст ошибок проходят редактирование (`internal/redact`).

## Разработка

Бэкенд:

```bash
go run ./cmd/webcam
```

Фронтенд с горячей перезагрузкой (проксирует `/api` на `localhost:8080`):

```bash
cd web
npm install
npm run dev          # http://localhost:5173
```

Полезные команды:

```bash
go test -race ./...            # Go-тесты
go vet ./...                   # статическая проверка
cd web && npm test             # Vitest: логика векторов PTZ
cd web && npm run typecheck    # tsc --noEmit
cd web && npm run build        # сборка в internal/webui/dist
make build                     # фронтенд + bin/webcam
make build-linux-amd64         # кросс-сборка под Linux x86_64
make build-linux-arm64         # кросс-сборка под Linux arm64
```

Кросс-сборка требует Node и npm на машине сборки; на сервере Node не нужен.

## Запуск на сервере (systemd)

Скопируйте на сервер каталог проекта (или хотя бы `bin/webcam` и `.env`), установите `ffmpeg` и создайте юнит:

```ini
# /etc/systemd/system/webcam.service
[Unit]
Description=Webcam viewer
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=webcam
WorkingDirectory=/opt/webcam
Environment=PATH=/usr/local/bin:/usr/bin:/bin
EnvironmentFile=/opt/webcam/.env
ExecStart=/opt/webcam/bin/webcam
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now webcam
sudo systemctl status webcam
```

Порт меняется через `WEBCAM_HTTP_ADDR` (например, `:9000`). Для доступа извне поставьте перед приложением reverse proxy с TLS и авторизацией.

Frigate разворачивается отдельно через Docker Compose по инструкции [`frigate/SETUP.md`](frigate/SETUP.md) (порты `5001` UI/API, `8554` RTSP, `8555` WebRTC). Для другой камеры/сервера см. раздел 12 «Развёртывание на другом сервере и другой камере».

## API

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/api/health` | `{"ok":true}` |
| GET | `/api/status` | состояние камеры, видео и PTZ |
| GET | `/api/stream.mjpg` | MJPEG-поток (`multipart/x-mixed-replace`) |
| POST | `/api/ptz/move` | `{"x":0.6,"y":0.0,"zoom":0.0}` — движение; значения в `[-1, 1]`, нулевой вектор запрещён |
| POST | `/api/ptz/stop` | остановить движение |
| POST | `/api/ptz/home` | вернуть в домашнюю позицию |

Пример ответа `/api/status`:

```json
{
  "camera": {
    "host": "192.168.0.25",
    "manufacturer": "H264",
    "model": "XM530V200_IPG-X6-WEQ2_8M",
    "firmware": "V5.00.R02.000807CA.10010.346824.S.ONVIF 21.06",
    "serial": "19a2…"
  },
  "video": {
    "configured_mode": "auto",
    "mode": "rtsp",
    "fps": 9.8,
    "viewers": 1,
    "last_frame_age_ms": 95,
    "error": ""
  },
  "ptz": {
    "pan": 0,
    "tilt": 0,
    "zoom": 0,
    "moving": false,
    "telemetry": false,
    "error": ""
  }
}
```

`video.mode`: `idle` (нет зрителей), `starting`, `rtsp`, `snapshot`, `offline`.
`video.last_frame_age_ms`: `null`, если с запуска конвейера кадров ещё не было (или он остановлен).
`ptz.telemetry`: `true`, только если камера хотя бы раз сообщила ненулевую позицию или `MoveStatus != IDLE`. У этой камеры `GetStatus` всегда возвращает нули и `IDLE`, поэтому интерфейс честно пишет «Камера не передаёт координаты», хотя движение и остановка работают.

## Диагностика

```bash
# 1. Статус приложения
curl -s http://localhost:8080/api/status

# 2. Снимок камеры (HTTP Basic)
curl -fsS -u "$CAMERA_USER:$CAMERA_PASSWORD" \
  "http://$CAMERA_HOST/webcapture.jpg?command=snap&channel=0" -o /tmp/snap.jpg

# 3. RTSP (переменные можно взять из .env: set -a; . ./.env; set +a)
ffprobe -v error -rtsp_transport tcp \
  -show_entries stream=codec_name,width,height,r_frame_rate -of json \
  "rtsp://$CAMERA_USER:$CAMERA_PASSWORD@$CAMERA_HOST:$CAMERA_RTSP_PORT/user=$CAMERA_USER_password=$CAMERA_PASSWORD_channel=0_stream=0.sdp?real_stream"
```

Типичные ситуации:

- **`video.mode = snapshot`** — RTSP не ответил за `RTSP_FALLBACK_AFTER` или `ffmpeg` недоступен. Проверьте `ffprobe` из п. 3 и наличие `ffmpeg` в `PATH` сервиса.
- **`video.mode = offline`** — нет ни RTSP, ни снимков; проверьте питание и сеть камеры. После её возвращения поток поднимется сам (в `auto` — со снимков; RTSP — после ухода всех зрителей и повторного входа).
- **`ptz.error`** — ONVIF-команда не дошла; текст ошибки показывается в панели. Watchdog всё равно пытается остановить камеру.
- Камера перезагружается около 35–40 секунд; в это время статус может показывать `starting`/`offline`, после чего поток восстановится без перезапуска приложения.

## Архитектура

```
web/ (React 19 + Vite + TS) ──build──► internal/webui/dist (go:embed)
                                              │
cmd/webcam/main.go ──► internal/config ──► internal/server
                                              │          │
                                   internal/video   internal/onvif
                                   Streamer + Hub   SOAP + WS-Security
                                     │        │          │
                                  ffmpeg   снимки    internal/ptz (watchdog)
```

- `internal/video.Streamer` запускает конвейер по первому зрителю и останавливает после `STREAM_IDLE_TIMEOUT`; `Hub` раздаёт последний JPEG всем подписчикам (медленные пропускают кадры).
- `internal/onvif` — минимальный ONVIF-клиент: `GetDeviceInformation`, `GetProfiles`, `GetStreamUri`, `GetStatus`, `ContinuousMove`, `Stop`, `GotoHomePosition`; WS-Security `PasswordDigest`.
- `internal/ptz.Controller` сериализует команды, взводит watchdog на `PTZ_MOVE_TTL` и кэширует телеметрию на 1 с.
- `internal/server` — REST API, MJPEG, статика со SPA-fallback; `Stop`/`Home` не отменяются при закрытии вкладки.
- `web/src` — `hooks/useStatus`, `hooks/usePtz`, `components/Viewfinder`, `components/PtzPanel`, `lib/vectors` (чистая логика векторов, покрыта Vitest).

Спецификация: [`docs/superpowers/specs/2026-12-19-webcam-viewer-design.md`](docs/superpowers/specs/2026-12-19-webcam-viewer-design.md). План: [`docs/superpowers/plans/2026-12-19-webcam-viewer.md`](docs/superpowers/plans/2026-12-19-webcam-viewer.md).

## Безопасность и ограничения

- **Авторизации нет** по задумке: любой, кто видит порт, может смотреть видео и управлять камерой. Не публикуйте приложение в интернет без reverse proxy с TLS и аутентификацией; держите камеру и сервер в доверенной сети.
- Пароль камеры хранится в `.env` (права `600`, файл в `.gitignore`). Он не пишется в логи и API, но при RTSP-режиме передаётся `ffmpeg` аргументом `-i`, поэтому виден локальным пользователям сервера в списке процессов (`ps`). Ограничьте доступ к серверу.
- Камера общается по незашифрованным HTTP/RTSP в локальной сети.
- HEVC 2304×2592 декодируется `ffmpeg` программно. Если на сервере не хватает CPU, уменьшите `STREAM_FPS`/`STREAM_WIDTH` или включите `VIDEO_MODE=snapshot`.
- MJPEG — компромисс для простоты: браузер получает готовые JPEG-кадры без HLS/WebRTC-задержек и лишних зависимостей.
- В snapshot-режиме кадр 640×720 и частота около 6 fps (ограничение камеры).
- Аудио, архив, пресеты PTZ, детекция движения, несколько камер и выбор качества в интерфейсе не входят в задачу.
