# Установка Frigate с нуля: камера, PTZ, запись, Semantic Search и атрибуты машин

Инструкция описывает развёртывание Frigate `0.18.4` с нуля до состояния рабочей установки в `frigate/` на этой машине:
камера `camera1` (`192.168.0.25`), PTZ через ONVIF, запись по движению с зоной и маской, распознавание объектов,
Semantic Search (Jina CLIP v1), а также дообученные атрибуты автомобиля **цвет** и **кузов**.

## 0. Что должно получиться

- Frigate запущен в Docker Compose, UI/API на `http://localhost:5001`, контейнер `frigate` в статусе `healthy`.
- Камера `camera1` идёт через внутренний RTSP-restream go2rtc (`rtsp://127.0.0.1:8554/camera1` внутри контейнера), detect `640×720` при `5 fps`, качество `excellent`/`fair`.
- PTZ через ONVIF (`192.168.0.25:8899`): `/api/camera1/ptz/info` возвращает `pt`, `zoom`, `pt-r`, `zoom-r`, `zoom-a`, `focus`; в Live-виде работают кнопки движения/зума.
- Запись включена: только по движению (`motion.days: 7`, continuous `0`), алерты хранятся 14 дней, детекции 7 дней, снапшоты 7 дней.
- Зона `motion_area` обязательна (`required_zones`) для алертов, детекций и снапшотов; маска `timestamp` исключает часы камеры из движения.
- Отслеживаются объекты: `person`, `car`, `bus`, `motorcycle`, `bicycle`, `dog`, `cat`, `bird`, `horse`, `sheep`, `cow`, `bear` (без `truck` — CPU-модель его не поддерживает).
- Semantic Search включён (`jinav1`, `small`, CPU): работает `/api/events/search?query=red%20car`, поиск похожих объектов.
- Две custom-классификации атрибутов для `car`:
  - `цвет` (`threshold: 0.65`): `белый`, `серый`, `чёрный`, `красный`;
  - `кузов` (`threshold: 0.75`): `седан`, `хэтчбек`, `кроссовер`.
- Атрибуты появляются в событиях (`data.цвет`, `data.кузов`, `data.*_score`) и отображаются в UI **Explore → детали объекта → Атрибуты классификации**. Для этого установлен патч `patches/event.py` (см. ниже).

---

## 1. Требования

- Docker Desktop / Docker Engine с `docker compose`.
- macOS Apple Silicon использует образ `ghcr.io/blakeblackshear/frigate:stable-standard-arm64`; на x86 используйте `stable-standard`.
- Камера доступна по RTSP и ONVIF; учётные данные камеры не храните в git (в примере — плейсхолдеры `CAMERA_USER` / `CAMERA_PASSWORD`).
- Порты на хосте по умолчанию: `5001` (UI/API; внутри контейнера `5000`, на macOS `5000` занят AirPlay), `8554` (RTSP restream), `8555/tcp+udp` (WebRTC).
- Интернет при первом запуске: скачиваются модели Semantic Search, распознавания лиц, LPR и весов MobileNetV2 для обучения. После скачивания всё лежит в `config/model_cache/` (можно перенести на другую машину).
- Ресурсы: Apple M4 Pro / 24 ГБ достаточно; контейнер обычно занимает 1–2 ядра и ~2–2,5 ГБ RAM. При обучении классификаторов — пиковый CPU; при одновременном обучении двух моделей RAM может кратковременно вырасти до ~5,5 ГБ, поэтому обучайте их последовательно (см. раздел 7).

## 2. Структура каталога

Скопируйте каталог `frigate/` из репозитория (в нём уже есть `docker-compose.yml`, шаблон `config/config.example.yml` и патч `patches/event.py`). Локальные данные — рабочий `config/config.yml`, скачанные модели `config/model_cache/`, записи `storage/` и датасеты `datasets/` — в git не входят:

```text
frigate/
├── docker-compose.yml
├── .gitignore
├── README.md
├── SETUP.md
├── config/
│   ├── config.example.yml     # шаблон без секретов (в git)
│   └── config.yml             # рабочий конфиг (создаётся из шаблона, chmod 600, в git не идёт)
├── patches/
│   └── event.py               # патч /api/events/explore для показа custom-атрибутов
├── datasets/                  # ЛОКАЛЬНО, не в git: ваши размеченные датасеты (если есть)
│   ├── цвет/dataset/{белый,серый,чёрный,красный}/*.png
│   └── кузов/dataset/{седан,хэтчбек,кроссовер}/*.png
└── storage/                   # создаётся Frigate: recordings/, clips/, db и т.д.
```

Если начинаете с пустого каталога, создайте его и скопируйте файлы шаблона и патча из репозитория:

```bash
cd frigate
mkdir -p config patches
cp config/config.example.yml config/config.yml
chmod 600 config/config.yml
```

`.gitignore` должен исключать рабочий конфиг, данные и локальные датасеты:

```gitignore
config/*
!config/config.example.yml
storage/
datasets/
```

## 3. `docker-compose.yml`

Файл в репозитории:

```yaml
services:
  frigate:
    container_name: frigate
    image: ghcr.io/blakeblackshear/frigate:stable-standard-arm64
    restart: unless-stopped
    stop_grace_period: 30s
    shm_size: "512mb"
    volumes:
      - ./config:/config
      - ./patches/event.py:/opt/frigate/frigate/api/event.py:ro
      - ./storage:/media/frigate
      - type: tmpfs
        target: /tmp/cache
        tmpfs:
          size: 500000000
    ports:
      - "5001:5000" # UI/API (порт 5000 на macOS занят AirPlay)
      - "8554:8554" # RTSP restream
      - "8555:8555/tcp"
      - "8555:8555/udp"
    environment:
      TZ: Asia/Yekaterinburg
    logging:
      driver: json-file
      options:
        max-size: "10m"
        max-file: "3"
```

Патч `patches/event.py` — это копия `/opt/frigate/frigate/api/event.py` из образа с добавлением custom-атрибутов в ответ `/api/events/explore` (без него Explore UI получает события без полей `цвет`/`кузов`, и окно «Детали объекта» показывает «Атрибуты классификации: Ничего»). Он монтируется только на чтение.

## 4. Рабочий `config/config.yml`

Скопируйте шаблон и замените `CAMERA_USER` / `CAMERA_PASSWORD` на реальные учётные данные камеры (в двух местах: URL go2rtc и `cameras.camera1.onvif`). Не коммитьте `config.yml`. Полный шаблон — `config/config.example.yml`; ключевые блоки:

```yaml
auth:
  enabled: false
mqtt:
  enabled: false

detectors:
  cpu1:
    type: cpu
    num_threads: 4

birdseye:
  enabled: false

semantic_search:
  enabled: true
  model: jinav1
  model_size: small

objects:
  track:
    - person
    - car
    - bus
    - motorcycle
    - bicycle
    - dog
    - cat
    - bird
    - horse
    - sheep
    - cow
    - bear

go2rtc:
  streams:
    camera1:
      - "rtsp://CAMERA_USER:CAMERA_PASSWORD@192.168.0.25:554/user=CAMERA_USER_password=CAMERA_PASSWORD_channel=0_stream=0.sdp?real_stream"

record:
  enabled: true
  continuous:
    days: 0
  motion:
    days: 7
  alerts:
    pre_capture: 5
    post_capture: 5
    retain:
      days: 14
      mode: motion
  detections:
    pre_capture: 5
    post_capture: 5
    retain:
      days: 7
      mode: motion

snapshots:
  enabled: true
  timestamp: false
  bounding_box: true
  crop: false
  quality: 70
  retain:
    default: 7

cameras:
  camera1:
    enabled: true
    ffmpeg:
      output_args:
        record: preset-record-generic      # запись без аудио: у камеры битый AAC, из-за него зависало воспроизведение записей в браузере
      inputs:
        - path: rtsp://127.0.0.1:8554/camera1
          input_args: preset-rtsp-restream
          roles:
            - detect
            - record
    detect:
      enabled: true
      width: 640
      height: 720
      fps: 5
    onvif:
      host: 192.168.0.25
      port: 8899
      user: CAMERA_USER
      password: CAMERA_PASSWORD
    motion:
      mask:
        timestamp:
          friendly_name: "Дата и время камеры"
          enabled: true
          coordinates: "0.792,0.055,1,0.056,1,0.08,0.793,0.08"
      threshold: 70
    zones:
      motion_area:
        friendly_name: "Область движения"
        coordinates: "0,0.505,1,0.5,1,1,0,1"
        enabled: true
        inertia: 3
        loitering_time: 0
    review:
      alerts:
        required_zones: [motion_area]
      detections:
        required_zones: [motion_area]
    snapshots:
      required_zones: [motion_area]

version: 0.18-0

classification:
  custom:
    цвет:
      enabled: true
      name: цвет
      threshold: 0.65
      object_config:
        objects: [car]
        classification_type: attribute
    кузов:
      enabled: true
      name: кузов
      threshold: 0.75
      object_config:
        objects: [car]
        classification_type: attribute

face_recognition:
  enabled: true
lpr:
  enabled: true
detect:
  enabled: true
```

Пояснения:
- `record.output_args.record: preset-record-generic` = `-c copy -an` (видео копируется, аудио отбрасывается). Это важно: AAC-дорожка камеры (один пакет на сегмент) ломала HLS/MSE-воспроизведение записей в Chrome.
- `motion_area` сейчас охватывает нижнюю часть кадра (парковку); `required_zones` ограничивает события/клипы этой зоной. Маска `timestamp` убирает часы камеры в правом верхнем углу. Зону и маску можно менять в UI: `Settings → Camera configuration → Masks / Zones`.
- `semantic_search` `jinav1/small` работает на CPU; текстовые запросы — только на английском (`red car`, `person`, `dog`).
- `classification.custom` без файлов модели просто не даёт атрибутов; их нужно обучить (раздел 7).
- `face_recognition`/`lpr` включены как в рабочей установке; для них при первом старте скачиваются модели в `config/model_cache`.

## 5. Первый запуск

```bash
cd frigate
chmod 600 config/config.yml
docker compose up -d
```

Подождите 30–60 секунд до статуса `healthy`. На первом старте модели докачиваются в фоне: Semantic Search (`jina-clip-v1`, ~370 МБ) и LPR/facedet становятся готовы примерно через 3–5 минут после запуска — до этого `/api/stats.embeddings` может показывать нули, а `/api/events/search` ещё не работать. Готовность скачивания смотрите в `docker logs frigate --since 10m 2>&1 | grep -iE "Downloading complete|jina|facedet|paddleocr"`. Проверка:

```bash
docker compose ps --format "{{.Name}} {{.Status}}"           # frigate Up ... (healthy)
curl -s http://localhost:5001/api/version
curl -s http://localhost:5001/api/stats | python3 -m json.tool | head -60
curl -s http://localhost:5001/api/camera1/ptz/info
```

Ожидаемо:
- `/api/stats`: `cameras.camera1.camera_fps` ≈ 5, `process_fps` ≈ 5, `connection_quality` = `excellent` (или `fair` при просадках CPU), `detection_fps` > 0 при движении.
- `/api/camera1/ptz/info`: `features` включает `pt`, `zoom`, `pt-r`, `zoom-r`, `zoom-a`, `focus`.
- Первые записи появляются в `storage/recordings/ГГГГ-ММ-ДД/ЧЧ/camera1/` (проверка: `find storage/recordings -name '*.mp4' | tail -3`).
- В Live-виде камеры (`http://localhost:5001/live/camera1` или карточка `camera1` в UI) отображается картинка; кнопки PTZ внизу кадра работают (`move_right`/`stop` и т.п. — проверять аккуратно, камера физически поворачивается).
- В логах нет ошибок конфигурации: `docker logs frigate --since 2m 2>&1 | grep -iE "error|traceback"`.

## 6. Зоны, маски, алерты, PTZ

- Всё уже задано в `config.yml`; Frigate подхватывает изменения после `docker compose restart frigate` (или через UI, который сохраняет `config.yml`).
- `review.alerts`/`review.detections`/`snapshots` с `required_zones: [motion_area]`: событие/снапшот появляется, только если объект в зоне `motion_area` (нижняя часть кадра). Верхняя часть (окно/растение/корзина) события не создаёт.
- PTZ: `onvif` с `host/port/user/password`; автотрекинг не включён. Включение автотрекинга/пресетов — в UI камеры.

## 7. Дообучение классификаторов `цвет` и `кузов`

Frigate использует MobileNetV2 (alpha 0.35, TFLite, вход `224×224`). Тренировка запускается внутри контейнера: нужен TensorFlow (он есть в образе), при первом обучении скачиваются веса MobileNetV2 из интернета (~2 МБ).

### Вариант А: готовый локальный датасет (точное воспроизведение)

Датасеты в git не публикуются (это кадры с конкретного объекта; для новой камеры/места они не подходят). Если у вас есть локальная папка `frigate/datasets/` с подготовленными вырезками машин (PNG `224×224`, например перенесённая с рабочей машины или из приватного архива), скопируйте её в `storage/clips/`:

```bash
mkdir -p storage/clips/цвет storage/clips/кузов
cp -R datasets/цвет/dataset storage/clips/цвет/dataset
cp -R datasets/кузов/dataset storage/clips/кузов/dataset
```

Структура должна быть такой:

```text
storage/clips/цвет/dataset/белый/*.png
storage/clips/цвет/dataset/серый/*.png
storage/clips/цвет/dataset/чёрный/*.png
storage/clips/цвет/dataset/красный/*.png
storage/clips/кузов/dataset/седан/*.png
storage/clips/кузов/dataset/хэтчбек/*.png
storage/clips/кузов/dataset/кроссовер/*.png
```

### Вариант Б: свой датасет через UI

`Classification` в UI позволяет создать/выбрать модель, собрать примеры из событий камеры и разметить их по классам; папки те же — `storage/clips/<имя модели>/dataset/<класс>/`. Минимум 2 класса; для стабильности — 15–30 разнообразных примеров на класс (не берите подряд почти одинаковые кадры). Для новой сцены/машин добавьте примеры и переобучите.

### Тренировка

После старта Frigate (модели должны быть в `config.yml`, папки датасета — на месте):

```bash
curl -sS -X POST "http://localhost:5001/api/classification/%D1%86%D0%B2%D0%B5%D1%82/train"   # цвет
curl -sS -X POST "http://localhost:5001/api/classification/%D0%BA%D1%83%D0%B7%D0%BE%D0%B2/train" # кузов
```

(Имена URL-encoded: `цвет` = `%D1%86%D0%B2%D0%B5%D1%82`, `кузов` = `%D0%BA%D1%83%D0%B7%D0%BE%D0%B2`.)

**Обучайте модели последовательно**: отправьте первый `POST`, дождитесь в логах `Finished training <имя>`, затем отправляйте второй. Одна модель обучается ~1–3 минуты; если запустить обе одновременно, они конкурируют за CPU и суммарно могут занять ~5–6 минут. Промежуточных строк прогресса (эпох) в логах нет — записи появляются только по завершении (`Wrote training metadata ...` / `Finished training ...`), поэтому не перезапускайте обучение раньше чем через 3–4 минуты. Проверка:

```bash
docker logs frigate --since 5m 2>&1 | grep -E "Finished training|Successfully loaded updated model|Training failed"
ls -lh config/model_cache/цвет/model.tflite config/model_cache/цвет/labelmap.txt
ls -lh config/model_cache/кузов/model.tflite config/model_cache/кузов/labelmap.txt
```

Ожидаемо: `Finished training цвет`, `Successfully loaded updated model for цвет`, файлы `model.tflite` (~0.8 МБ) и `labelmap.txt`. Перезапуск Frigate не нужен — модель подхватывается на лету. Если пересоздать контейнер, `/root/.keras` с весами пропадёт; при следующей тренировке он скачается заново.

## 8. Проверка атрибутов

1. Дождитесь движения в кадре (человек/машина) — Frigate создаст событие.
2. API:

```bash
curl -sS "http://localhost:5001/api/events?limit=10" | python3 -c '
import sys, json
for e in json.load(sys.stdin):
    d = e.get("data") or {}
    a = {k: v for k, v in d.items() if k in ("цвет", "кузов", "цвет_score", "кузов_score")}
    if a: print(e["id"], e["label"], a)
'
```

Ожидаемо у событий с автомобилями: например `{'цвет': 'серый', 'цвет_score': 0.86, 'кузов': 'кроссовер', 'кузов_score': 0.95}`. Атрибут присваивается после ≥3 попыток классификации и согласия ≥60% попыток; для `цвет` порог `0.65`, для `кузов` — `0.75`. Старые события (до обучения) атрибутов не получат — только новые.

3. UI: `Explore` → клик по событию «Автомобиль» → окно «Детали объекта» → «Атрибуты классификации» (например, `серый`, `кроссовер`). Это работает благодаря патчу `patches/event.py`: без него `/api/events/explore` вырезает кастомные поля.
4. Фильтры Explore (`Больше фильтров → Атрибуты`) используют `/api/classification/attributes?object_type=car&group_by_model=true`.
5. Ограничение Frigate `0.18.4`: на странице **Review** (сетка/таймлайн записей) атрибуты не выводятся; они отображаются в Explore (детали объекта/фильтры), в API и MQTT.

## 9. Semantic Search

```bash
# дождитесь скачивания/загрузки модели
ls config/model_cache/jinaai/jina-clip-v1 2>/dev/null | head
curl -sS "http://localhost:5001/api/events/search?query=red%20car&limit=5" | head -c 500
```

Запросы на английском (`red car`, `person`, `dog`). Похожие объекты: в Explore открыть объект → `Find Similar` или `GET /api/events/search?search_type=similarity&event_id=<id>`. Модель `jinav1/small` работает на CPU (~0.4–0.6 с на объект; первый текстовый/графический запрос может быть дольше на прогрев). Важно: поиск и `similarity` работают только по **завершённым** событиям, для которых уже сохранена миниатюра и создан эмбеддинг; для ещё идущего события (`end_time: null`) поиск может вернуть пустой список, а в лог упадёт `Unable to handle embeddings request` — это нормально, дождитесь окончания события.

## 10. Изолированный проверочный прогон (для агента/теста)

Чтобы проверить эту инструкцию, не трогая рабочую установку `frigate`, разверните копию в отдельном каталоге и на других портах:

1. Создайте каталог (например, `/private/var/folders/.../T/opencode/frigate-repro`) и скопируйте туда `docker-compose.yml`, `config/config.example.yml`, `patches/event.py` (и локальный `datasets/`, если он есть на машине).
2. В `docker-compose.yml` замените `container_name: frigate` на `frigate-setup-test`, порты на `5101:5000`, `8654:8554`, `8655:8555/tcp`, `8655:8555/udp` (чтобы не конфликтовать с рабочим контейнером).
3. Создайте `config/config.yml` из `config.example.yml` и замените `CAMERA_USER`/`CAMERA_PASSWORD` на реальные данные камеры (в тесте на этой машине их можно прочитать из рабочего `frigate/config/config.yml`, не выводя в лог/ответ). Права `chmod 600 config/config.yml`.
4. Если есть локальный `datasets/`, скопируйте `datasets/цвет/dataset` → `storage/clips/цвет/dataset`, `datasets/кузов/dataset` → `storage/clips/кузов/dataset`; иначе соберите и разметьте датасет по варианту Б (раздел 7).
5. Запустите `docker compose up -d` (в каталоге теста, не в рабочем), дождитесь `healthy` (статус смотрите в `docker compose ps`; не используйте имя `frigate`, чтобы проверять именно тестовый контейнер: `docker compose ps` в тестовом каталоге).
6. Проверьте по разделам 5–8. **В командах разделов 5–9 заменяйте значения по умолчанию на тестовые**: `http://localhost:5001` → `http://localhost:5101`, `docker logs frigate` → `docker logs frigate-setup-test` (или `docker compose logs` из каталога теста), `docker exec frigate` → `docker exec frigate-setup-test`. Проверьте: `/api/stats` (камера, fps, качество), `/api/camera1/ptz/info`, записи в тестовом `storage/recordings`, скачивание моделей Semantic Search/LPR/face (подождите ~3–5 минут после первого старта), обучение `цвет` и `кузов` последовательно с ожиданием `Finished training` (каждое ~1–3 минуты), атрибуты в `/api/events` и `/api/events/explore`, `classification/attributes` и `/api/events/search` по завершённому событию.
7. **Не** нажимайте PTZ-кнопки движения, не меняйте настройки камеры и не останавливайте/не перезапускайте рабочий контейнер `frigate` и не меняйте его файлы.
8. После проверки остановите и удалите тестовый контейнер (`docker compose down` в тестовом каталоге); каталог можно удалить.

## 11. Ограничения и заметки

- Запись идёт в исходном HEVC `2304×2592` (программное декодирование на CPU); при нехватке ресурсов уменьшите `detect.fps` или используйте субпоток.
- CPU-детектор Frigate не поддерживает `truck`; часть грузовиков может определяться как `car`.
- Модели `цвет`/`кузов` обучены на машинах этой камеры в заснеженную погоду; для других ракурсов/машин добавьте примеры в датасет и переобучите через UI или `POST /api/classification/<имя>/train`.
- В рабочем `config.yml` может остаться старая неиспользуемая модель `машина` (`sub_label`, 1 класс) — она не обучена и в шаблоне `config.example.yml` её нет.
- Авторизация отключена: доступ к `http://<хост>:5001` даёт полный контроль (настройки, PTZ, записи). Держите только в доверенной сети; для внешнего доступа — reverse proxy с TLS и авторизацией.
- Пароли храните только в `config/config.yml` (`chmod 600`) и не коммитьте; `config/*`, `storage/` и `datasets/` в `.gitignore`.
- В репозиторий не входят: `config/config.yml` (пароль камеры), `config/model_cache/` (скачанные/обученные модели, ~550 МБ), `storage/` (записи и БД), `datasets/` (вырезки машин с конкретного объекта).

## 12. Развёртывание на другом сервере и другой камере

Репозиторий содержит обе части системы: приложение «Смотровая» (корень, `cmd/`, `internal/`, `web/`) и Frigate (`frigate/`). При переносе на другой сервер с камерой той же модели, но в другом месте:

1. **Код и зависимости.**
   ```bash
   git clone <repo-url> webcam
   cd webcam
   go version          # 1.22+
   command -v ffmpeg   # нужен «Смотровой» для RTSP→MJPEG
   ```
   Для сервера без Go/Node соберите бинарник на машине разработки: `make build-linux-amd64` (или `build-linux-arm64`) и скопируйте `bin/webcam-*`; для Frigate нужен только Docker Compose.
2. **Приложение «Смотровая».** `cp .env.example .env`, заполните `CAMERA_HOST`, `CAMERA_USER`, `CAMERA_PASSWORD`, при необходимости порт/режим; `chmod 600 .env`. Для локальной сборки: `make build`; на сервере — systemd-юнит из корневого `README.md`.
3. **Frigate.**
   - `cd frigate && mkdir -p config patches && cp config/config.example.yml config/config.yml && chmod 600 config/config.yml`.
   - В `config.yml` замените `192.168.0.25`, `CAMERA_USER`, `CAMERA_PASSWORD` в `go2rtc.streams.camera1` и `cameras.camera1.onvif` на адрес/учётные данные новой камеры; при необходимости поправьте `TZ` в `docker-compose.yml`. Для x86-сервера замените образ на `ghcr.io/blakeblackshear/frigate:stable-standard`, для arm64 оставьте `stable-standard-arm64`.
   - Запустите `docker compose up -d`, проверьте `/api/stats` и `/api/camera1/ptz/info`.
   - **Зона и маска** сейчас заданы под текущий ракурс (`motion_area` — нижняя часть кадра, `timestamp` — часы справа сверху). На новой камере откройте кадр и поправьте координаты в UI (`Settings → Camera configuration → Masks / Zones`) или в YAML.
   - **Классификаторы `цвет`/`кузов`** обучены на машинах и ракурсе текущего объекта; на новом месте модель нужно переобучить на местных кадрах (раздел 7, вариант Б): создайте модели через UI `Classification` или оставьте блок `classification.custom` в конфиге и подготовьте датасеты в `storage/clips/цвет/dataset` и `storage/clips/кузов/dataset`, затем запустите обучение. Если классификация на новом объекте не нужна — удалите блок `classification.custom` и не обучайте модели.
   - При необходимости отключите `face_recognition`/`lpr` (если не используются) — меньше моделей скачивается при первом старте.
   - Первый старт скачает модели Semantic Search/LPR/face заново (~550 МБ, нужен интернет); при желании перенесите `config/model_cache/` с рабочей машины (в git не входит).
4. **Не коммитьте** после настройки `.env`, `frigate/config/config.yml`, `frigate/storage/`, `frigate/config/model_cache/` и локальные датасеты — они уже в `.gitignore`.
