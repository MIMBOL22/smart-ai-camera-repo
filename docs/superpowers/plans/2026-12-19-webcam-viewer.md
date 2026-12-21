# Webcam Viewer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Go-бэкенд + React/Vite-фронтенд для просмотра живого видео с IP-камеры `192.168.0.25` и управления PTZ без авторизации.

**Architecture:** Один Go-бинарник со встроенной статикой. `internal/video.Streamer` запускает конвейер по первому зрителю: `ffmpeg` (RTSP→JPEG) с авто-фолбэком на опрос `webcapture.jpg`; `video.Hub` раздаёт последний JPEG через `multipart/x-mixed-replace`. `internal/onvif` — минимальный SOAP/WS-Security клиент; `internal/ptz.Controller` сериализует команды и держит watchdog авто-стопа. React-фронтенд опрашивает `/api/status` и шлёт PTZ-команды по удержанию.

**Tech Stack:** Go 1.22+ (только stdlib), React 19, TypeScript, Vite, Vitest, ffmpeg на сервере (только для RTSP-режима), Playwright для ручной браузерной проверки.

**Spec:** `docs/superpowers/specs/2026-12-19-webcam-viewer-design.md`

## Global Constraints

- Модуль Go: `webcam`; внешних Go-зависимостей нет.
- Никаких секретов в коде, логах, JSON API, тестах и документации; пароль только в `.env` (`.gitignore`). Все ошибки/URL проходят `internal/redact`.
- Рабочая папка — не git-репозиторий; коммиты не создаются.
- UI на русском; стиль — `china-frontend` (paper/ink, serif-заголовки, системный sans, self-hosted `JetBrains Mono` для данных, один акцент, без градиентов/стекла/крупных радиусов/CDN).
- TDD: сначала падающий тест, затем минимальная реализация, затем рефакторинг.
- Все Python/Node-инструменты запускать через `zsh -lc '...'` (login-shell PATH содержит go, node, ffmpeg).
- Камера: настройки не менять; PTZ-проверка — только короткими движениями с обязательным `Stop`/`Home`.

---

### Task 1: Каркас модуля, конфиг и редактирование секретов

**Files:**
- Create: `go.mod`, `.gitignore`, `.env.example`
- Create: `internal/redact/redact.go`, `internal/redact/redact_test.go`
- Create: `internal/config/config.go`, `internal/config/config_test.go`

**Interfaces:**
- Produces: `redact.URL(string) string`, `redact.Text(string, ...string) string`
- Produces: `config.Config`, `config.Load(dir string) (Config, error)`, `config.FromLookup(lookup func(string) (string, bool)) (Config, error)`

- [ ] **Step 1: Написать падающие тесты `redact_test.go`**: userinfo (`rtsp://u:p@h/x` → `rtsp://***@h/x`), XM-путь (`user=bob_password=s3cret_` → `user=***_password=***_`), query (`?password=x`), произвольное вхождение секрета, смешанный URL. Запустить `go test ./internal/redact` — должен упасть.
- [ ] **Step 2: Реализовать `redact.go`** (regexp для `(rtsp|rtsps|http|https)://userinfo@`, `user=..._password=..._`, `(?i)(password|pass|pwd)=...`; затем `strings.ReplaceAll` для каждого непустого секрета). Тест зелёный.
- [ ] **Step 3: Написать падающие тесты `config_test.go`**: значения по умолчанию, приоритет env над `.env`, ошибка при пустых `CAMERA_USER`/`CAMERA_PASSWORD`, неверный `VIDEO_MODE`, `STREAM_WIDTH` нечётен/вне диапазона, `SNAPSHOT_FPS=9`, `CAMERA_RTSP_URL` сохраняется как есть. Запустить — упасть.
- [ ] **Step 4: Реализовать `config.go`**: таблица из спеки §3.2; `.env` парсится построчно (`KEY=VALUE`, `export`, кавычки, комментарии), env перекрывает `.env`; `FromLookup`; валидация. Тесты зелёные.
- [ ] **Step 5: Создать `go.mod`** (`module webcam`, `go 1.22`), `.gitignore` (`.env`, `bin/`, `internal/webui/dist/*`, `!internal/webui/dist/.gitkeep`, `web/node_modules/`, `web/dist/`), `.env.example`.

Run: `go test ./internal/redact ./internal/config`

---

### Task 2: ONVIF-клиент

**Files:**
- Create: `internal/onvif/client.go` (клиент, SOAP, WS-Security, GetServices/GetDeviceInformation/GetProfiles/GetStreamUri)
- Create: `internal/onvif/ptz.go` (GetStatus, ContinuousMove, Stop, GotoHomePosition)
- Create: `internal/onvif/rtsp.go` (AuthorizeRTSPURL, DefaultRTSPURL)
- Create: `internal/onvif/client_test.go`, `internal/onvif/ptz_test.go`, `internal/onvif/rtsp_test.go`

**Interfaces:**
- Produces: `onvif.NewClient(host string, port int, user, pass string) *Client`
- Produces: `Client.GetDeviceInformation(ctx) (DeviceInfo, error)`, `Client.GetProfiles(ctx) ([]Profile, error)`, `Client.GetStreamURI(ctx, token string) (string, error)`
- Produces: `Client.GetStatus(ctx, token string) (PTZStatus, error)`, `Client.ContinuousMove(ctx, token string, x, y, zoom float64) error`, `Client.Stop(ctx, token string) error`, `Client.GotoHomePosition(ctx, token string) error`
- Produces: `onvif.AuthorizeRTSPURL(raw, host string, port int, user, pass string) (string, error)`, `onvif.DefaultRTSPURL(host string, port int, user, pass string) string`
- Types: `DeviceInfo{Manufacturer, Model, FirmwareVersion, SerialNumber, HardwareID string}`, `Profile{Token, Name string}`, `PTZStatus{Pan, Tilt, Zoom float64; Moving bool; PanTiltState, ZoomState string}`

- [ ] **Step 1: Падающие тесты WS-Security**: фиксированные `now`/`rand` (поля клиента), эталонный `PasswordDigest = base64(sha1(nonce + created + password))`, заголовок содержит `UsernameToken`, `PasswordDigest`, `Nonce`, `Created`, `mustUnderstand="1"` и не содержит пароль открытым текстом. Запустить — упасть.
- [ ] **Step 2: Падающие httptest-тесты**: сервер отвечает по `SOAPAction`; проверить `GetServices` (XAddr используются), fallback на `/onvif/media_service` при ошибке `GetServices`, `GetDeviceInformation`, `GetProfiles`, `GetStreamURI` (trim пробела в конце URI), `GetStatus` (парсинг нулей/ненулевых значений и `MoveStatus`), `ContinuousMove` (тело содержит `x/y/zoom`, `Timeout PT2S`, velocity spaces), `Stop`, `GotoHomePosition`, SOAP Fault → читаемая ошибка, отсутствие пароля в тексте ошибки.
- [ ] **Step 3: Реализовать `client.go` и `ptz.go`** по спеке §3.3: SOAP 1.2, `Content-Type: application/soap+xml; charset=utf-8`, `SOAPAction` в кавычках, `Connection: close`, таймаут 10 с, ленивый `loadServices` один раз, `redact.Text` для ошибок. Тесты зелёные.
- [ ] **Step 4: Падающие тесты `rtsp_test.go`**: XM URL с `&onvif=0` и пробелом → userinfo + заменённые `user/password` в пути, `&onvif=0` удалён, query `?real_stream` сохранён; обычный URL → только userinfo; пустой raw → `DefaultRTSPURL`; экранирование спецсимволов в userinfo.
- [ ] **Step 5: Реализовать `rtsp.go`**, тесты зелёные.

Run: `go test ./internal/onvif`

---

### Task 3: Видео-примитивы — JPEG-парсер, hub, snapshot, ffmpeg

**Files:**
- Create: `internal/video/jpeg.go`, `internal/video/jpeg_test.go`
- Create: `internal/video/hub.go`, `internal/video/hub_test.go`
- Create: `internal/video/snapshot.go`, `internal/video/snapshot_test.go`
- Create: `internal/video/ffmpeg.go`, `internal/video/ffmpeg_test.go`

**Interfaces:**
- Produces: `splitJPEG(r io.Reader, maxBytes int, emit func([]byte) error) error` (package-private, тестируется в пакете)
- Produces: `NewHub() *Hub`; `(*Hub).Publish([]byte)`, `Subscribe() (<-chan []byte, func())`, `Last() ([]byte, time.Time)`, `Clear()`
- Produces: `SnapshotOptions{BaseURL, User, Pass string; FPS int; Client *http.Client; StallTimeout time.Duration; Now func() time.Time}`, `NewSnapshotSource(SnapshotOptions) *SnapshotSource`, `(*SnapshotSource).Name() string`, `Run(ctx, publish func([]byte)) error`
- Produces: `FFmpegOptions{URL string; FPS, Width, Quality int; FirstFrameTimeout, StallTimeout time.Duration; Bin string; Command func(ctx context.Context, name string, args ...string) *exec.Cmd}`, `NewFFmpegSource(FFmpegOptions) *FFmpegSource`, `(*FFmpegSource).Name()`, `Args() []string`, `Run(ctx, publish func([]byte)) error`
- Produces: `Source` интерфейс `{Name() string; Run(ctx context.Context, publish func([]byte)) error}`

- [ ] **Step 1: Падающие тесты `jpeg_test.go`**: два кадра, склеенные через границы чанков; мусор до SOI; несколько кадров в одном чанке; превышение `maxBytes` → ошибка; пустой поток → `nil` без кадров.
- [ ] **Step 2: Реализовать `jpeg.go`** (буфер, поиск SOI/EOI, лимит). Зелёные.
- [ ] **Step 3: Падающие тесты `hub_test.go`**: доставка нескольким подписчикам; медленный подписчик получает самый свежий кадр (drop-old); отписанный не получает; `Last`/`Clear`.
- [ ] **Step 4: Реализовать `hub.go`** (мьютекс, map подписчиков с буфером 1, publish с заменой старого кадра). Зелёные.
- [ ] **Step 5: Падающие тесты `snapshot_test.go`** (httptest): успешные снимки идут в `publish` и проверяют Basic Auth; при 500 дольше `StallTimeout` `Run` возвращает ошибку; неверный Content-Type/не-JPEG → ошибка после StallTimeout; отмена ctx → `context.Canceled`.
- [ ] **Step 6: Реализовать `snapshot.go`**: 2 воркера, тикер `FPS` (неблокирующая выдача заданий), `fetch` с проверкой статуса/типа/размера/маркеров JPEG, `StallTimeout` от последнего успешного кадра. Зелёные.
- [ ] **Step 7: Падающие тесты `ffmpeg_test.go`**: `Args()` содержит `-rtsp_transport tcp`, URL, `fps=<fps>,scale=<width>:-2`, `-c:v mjpeg`, `-q:v`, `-an`, `pipe:1`; таймаут без кадров (подменить `Command` на `sleep`) → ошибка «не получил кадр» с указанием таймаута; таймаут без утечки URL-пароля в тексте ошибки.
- [ ] **Step 8: Реализовать `ffmpeg.go`**: `exec.CommandContext`, stdout → `splitJPEG`, stderr → `tailBuffer` (8 КБ, мьютекс), watchdog первого кадра/застоя (таймер сбрасывается сигналом о кадре, по срабатыванию — отмена контекста и ошибка), классификация ошибок (отмена родителя → `ctx.Err()`, таймаут, ненулевой выход с очищенным stderr), `redact.Text`. Зелёные.

Run: `go test ./internal/video`

---

### Task 4: Гибридный `Streamer`

**Files:**
- Create: `internal/video/streamer.go`, `internal/video/streamer_test.go`, `internal/video/mjpeg.go`

**Interfaces:**
- Produces: `StreamerConfig{Mode string; FallbackAfter, IdleTimeout, RestartDelay, FirstFrameTimeout, StallTimeout time.Duration; RTSPFactory func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error); SnapshotFactory func() Source; Now func() time.Time; Logf func(string, ...any)}`
- Produces: `NewStreamer(cfg StreamerConfig) *Streamer`; `(*Streamer).Subscribe() (<-chan []byte, func())`; `Status() Status`; `Hub() *Hub`; `Close()`
- Produces: `Status{ConfiguredMode, Mode string; FPS float64; Viewers int; LastFrameAgeMS *int64; Error string}` с JSON-тегами из спеки §3.7
- Produces: `WriteMJPEGPart(w io.Writer, jpeg []byte) error`, `MJPEGContentType = "multipart/x-mixed-replace; boundary=frame"`

- [ ] **Step 1: Падающие тесты `streamer_test.go`** с фейковыми источниками (`fakeSource{name, run}`) и `eventually`-хелпером:
  - `auto`: RTSP сразу падает → первый кадр от snapshot, `mode=snapshot`, `configured_mode=auto`, `error=""`;
  - `auto`: RTSP даёт кадр и висит → `mode=rtsp`, snapshot-фабрика не вызывалась;
  - `auto`: RTSP молчит дольше `FallbackAfter` → кадр от snapshot;
  - `rtsp`: источник с кадром и ошибкой → перезапуск через `RestartDelay`, статус снова `rtsp`;
  - `snapshot`: источник сразу с ошибкой → `mode=offline`, `error!=""`, попытки перезапускаются;
  - idle: после `release()` через `IdleTimeout` статус `idle`, `viewers=0`, `last_frame_age_ms=null`, hub очищен, контекст источника отменён; повторный `Subscribe` до таймаута отменяет остановку;
  - fps: несколько кадров → `fps>0`, `last_frame_age_ms` не null; `Close` отменяет источник.
- [ ] **Step 2: Реализовать `streamer.go`**: поколения (`gen`) для защиты от старых публикаций, мьютекс, `viewers`, `running`, `cancel`, `idleTimer`, `frameTimes` (окно 2 с), `publishFrame`, `runAuto`/`runRTSPOnly`/`runSnapshotOnly`, `sleepCtx`, `Close`. Зелёные под `go test -race ./internal/video`.
- [ ] **Step 3: Падающие тесты `mjpeg_test.go`**: `WriteMJPEGPart` формирует `--frame\r\nContent-Type: image/jpeg\r\nContent-Length: N\r\n\r\n<jpeg>\r\n`; `MJPEGContentType`.
- [ ] **Step 4: Реализовать `mjpeg.go`**, зелёные.

Run: `go test -race ./internal/video`

---

### Task 5: PTZ-контроллер с watchdog и телеметрией

**Files:**
- Create: `internal/ptz/controller.go`, `internal/ptz/controller_test.go`

**Interfaces:**
- Produces: `Driver` интерфейс `{Move(ctx, x,y,zoom float64) error; Stop(ctx) error; Home(ctx) error; Status(ctx) (onvif.PTZStatus, error)}`
- Produces: `NewController(driver Driver, moveTTL time.Duration, logf func(string, ...any)) *Controller`
- Produces: `(*Controller).Move(ctx, x,y,zoom float64) error`, `Stop(ctx) error`, `Home(ctx) error`, `View(ctx) View`
- Produces: `ErrInvalidVector`; `View{Pan, Tilt, Zoom float64; Moving bool; Telemetry bool; Error string}` с JSON-тегами `pan,tilt,zoom,moving,telemetry,error`
- Константы: `statusCacheTTL = 1s`, `statusTimeout = 2s`, `stopTimeout = 5s`.

- [ ] **Step 1: Падающие тесты `controller_test.go`** с `fakeDriver` (мьютекс + записи вызовов + управляемые ошибки):
  - валидация: NaN/Inf/|x|>1/|y|>1/|zoom|>1/нулевой вектор → `errors.Is(err, ErrInvalidVector)`, драйвер не вызван; допустимый `(0.6,0,0)` → `Move` вызван с теми же значениями;
  - watchdog: `Move` при `moveTTL=150ms` → через ≤600 мс ровно один `Stop`; ошибка `Stop` не паникует;
  - продление: `Move`, пауза 75 мс, `Move`, пауза 100 мс → `Stop` ещё нет; затем в пределах 600 мс ровно один `Stop`;
  - явный `Stop` отменяет watchdog (ровно один `Stop`); `Home` вызывает `Home` и снимает таймер;
  - `View`: нули/IDLE → `Telemetry=false`; ненулевая позиция или `Moving=true` → `Telemetry=true` навсегда; кэш не чаще раза в `statusCacheTTL` (в тесте уменьшить поле); ошибка `Status` → `Error!=""`, `View` не падает и возвращает прошлые значения; успешный `Move` очищает ошибку команды.
- [ ] **Step 2: Реализовать `controller.go`**: `cmdMu` для сетевых вызовов, `mu` для таймера/поколения/ошибок/телеметрии/кэша; `Move` валидирует, вызывает драйвер, взводит `time.AfterFunc(ttl, watchdog(gen))`; watchdog под `cmdMu` перепроверяет поколение/таймер и вызывает `Stop` с отдельным контекстом; `Stop`/`Home` увеличивают поколение и останавливают таймер; `View` обновляет кэш `GetStatus` с таймаутом 2 с. Зелёные под `go test -race ./internal/ptz`.

Run: `go test -race ./internal/ptz`

---

### Task 6: HTTP-сервер, API и статика

**Files:**
- Create: `internal/server/server.go`, `internal/server/handlers.go`, `internal/server/statics.go`, `internal/server/server_test.go`

**Interfaces:**
- Produces: `PTZ` интерфейс `{Move(ctx, x,y,zoom float64) error; Stop(ctx) error; Home(ctx) error; View(ctx) ptz.View}`
- Produces: `Config{CameraHost string; CameraInfo onvif.DeviceInfo; Streamer *video.Streamer; PTZ PTZ; Static fs.FS; Logf func(string, ...any)}`
- Produces: `New(cfg Config) http.Handler`
- JSON: `StatusResponse{Camera CameraStatus "camera"; Video video.Status "video"; PTZ ptz.View "ptz"}`; `CameraStatus{host, manufacturer, model, firmware, serial}`.
- Маршруты: `GET /api/status`, `GET /api/stream.mjpg`, `POST /api/ptz/move`, `POST /api/ptz/stop`, `POST /api/ptz/home`, `GET /api/health`, `/api/` → 404 JSON, `/` → статика/SPA.

- [ ] **Step 1: Падающие тесты `server_test.go`** (helper `newTestServer`: Streamer в режиме snapshot с фейковым источником, выдающим валидный JPEG каждые 10 мс; PTZ — реальный `ptz.Controller` с фейковым драйвером; статика — `fstest.MapFS{"index.html":..., "assets/app.js":...}`):
  - `/api/health` → 200 `{"ok":true}`;
  - `/api/status` → поля `camera/video/ptz`, `telemetry` из драйвера, `viewers=0`, `last_frame_age_ms=null`; после `View` с ненулевой позицией `telemetry=true` и остаётся `true` после возврата нулей;
  - `/api/stream.mjpg`: заголовки `Content-Type`, `Cache-Control`, `Pragma`, `X-Content-Type-Options`; первая часть соответствует формату; после отмены запроса `viewers` возвращается к 0; при отмене контекста сервер не падает (hop-by-hop `Connection` Go не пробрасывает — это не проверяем);
  - `/api/ptz/move`: валидный JSON `{"x":0.6,"y":0,"zoom":0}` → 200 `{"ok":true}` и вызов драйвера; битый JSON → 400; NaN/нули/`x=2` → 400; ошибка драйвера → 502 `{"error":"..."}`; неизвестное поле → 400;
  - `/api/ptz/stop`, `/api/ptz/home` → 200 и вызовы драйвера; ошибка драйвера → 502;
  - `POST /api/status` → 405; `GET /api/nope` → 404 JSON; `GET /` → 200 `index.html`; `GET /some/spa/path` → `index.html`; `GET /assets/app.js` → 200 JS; `GET /assets/missing.js` → 404; `GET /../go.mod` не отдаёт файл вне FS.
- [ ] **Step 2: Реализовать `statics.go`** (санитизация пути, `fs.Stat`, SPA-fallback только для путей без расширения, MIME-карта для js/css/svg/woff2/json/ico, `Cache-Control` для `assets/`, `X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options`; 503 с текстом «Фронтенд не собран: выполните make web-build», если `index.html` нет).
- [ ] **Step 3: Реализовать `handlers.go`**: JSON-хелперы, лимит тела 64 КБ, `DisallowUnknownFields`, маппинг `ptz.ErrInvalidVector` → 400, прочие ошибки PTZ → 502; MJPEG-хендлер: `Subscribe` + `defer release`, заголовки, начальный `Hub().Last()`, цикл `select { r.Context().Done(); frame := <-ch }`, `WriteMJPEGPart` + `http.Flusher.Flush()`.
- [ ] **Step 4: Реализовать `server.go`**: `ServeMux` с method-паттернами Go 1.22, middleware логирования (метод, путь, код, длительность) и `nosniff`, обёртка `statusWriter` с `Flush`/`Unwrap`. Тесты зелёные.

Run: `go test -race ./internal/server`

---

### Task 7: Точка входа, embed, Makefile

**Files:**
- Create: `cmd/webcam/main.go`
- Create: `internal/webui/embed.go`, `internal/webui/dist/.gitkeep`
- Create: `Makefile`

**Interfaces:**
- `main`: `config.Load(".")`, логгер, ONVIF-клиент, `resolveProfile` (первый профиль из `GetProfiles`, иначе `"000"`), `resolveCameraInfo` (при ошибке — пустой `DeviceInfo` + warning), `rtspFactory` (GetStreamUri → `AuthorizeRTSPURL` → `NewFFmpegSource`), `snapshotFactory` (`NewSnapshotSource` с `http://<host>`), `video.NewStreamer`, `ptz.NewController`, `server.New`, `http.Server{ReadHeaderTimeout: 5s, IdleTimeout: 60s}`, сигнал → `streamer.Close()`, `srv.Close()`, лог запуска.
- `cameraPTZDriver{client *onvif.Client; token string}` реализует `ptz.Driver` (Move→ContinuousMove, Stop, Home→GotoHomePosition, Status→GetStatus).
- `internal/webui`: `//go:embed all:dist`, `func FS() fs.FS`.
- `Makefile`: `web-deps`, `web-build`, `build`, `test`, `run`, `build-linux-amd64`, `build-linux-arm64` (через `CGO_ENABLED=0 GOOS=linux GOARCH=... go build -trimpath -ldflags="-s -w" -o bin/webcam-<arch> ./cmd/webcam`).

- [ ] **Step 1: Создать `internal/webui/dist/.gitkeep` и `embed.go`**; проверить `go build ./internal/webui`.
- [ ] **Step 2: Реализовать `main.go`** и `Makefile`; `go vet ./...`, `go build ./...` без ошибок.
- [ ] **Step 3: Smoke-тест без фронта**: запустить `go run ./cmd/webcam` с env (креды из `.env`, создать локально, `chmod 600`), проверить `curl -s localhost:8080/api/health`, `/api/status` (модель камеры заполнена, `mode=idle`). Остановить.

Run: `go vet ./... && go build ./...`

---

### Task 8: Frontend — каркас, логика векторов, API и хуки

**Files:**
- Create: `web/package.json`, `web/tsconfig.json`, `web/vite.config.ts`, `web/index.html`
- Create: `web/src/main.tsx`, `web/src/lib/vectors.ts`, `web/src/lib/vectors.test.ts`
- Create: `web/src/api.ts`, `web/src/hooks/useStatus.ts`, `web/src/hooks/usePtz.ts`

**Interfaces:**
- `vectors.ts`: `Vec3{x,y,zoom}`, `DIRECTIONS` (8 направлений: N, NE, E, SE, S, SW, W, NW с единичными x/y), `clampSpeed`, `combineVectors(active: Vec3[], speed: number): Vec3`.
- `api.ts`: типы `Status`, `CameraStatus`, `VideoStatus`, `PtzView`, `Mode`; `fetchStatus(signal?)`, `postMove(v: Vec3)`, `postStop()`, `postHome()`; ошибки — `Error` с текстом из `{error}` или «HTTP N».
- `useStatus(intervalMs=1000)`: `{status, online}`; опрос без наложений, `AbortController` при размонтировании.
- `usePtz(speed)`: `{press(id, vec), release(id), releaseAll(), home(), stop(), activeIds: Set<string>, error, clearError}`; keepalive 500 мс; stop при отпускании последнего, `blur`, `visibilitychange`, `pagehide`, размонтировании; при ошибке `move` — снять удержания и попытаться `stop`.

- [ ] **Step 1: Создать `package.json`** (deps: react, react-dom, `@fontsource/jetbrains-mono`; devDeps: vite, `@vitejs/plugin-react`, typescript, `@types/react`, `@types/react-dom`, vitest; scripts: `dev`, `build` (`tsc --noEmit && vite build`), `typecheck`, `test` (`vitest run`)). Установить `npm install` через `zsh -lc`.
- [ ] **Step 2: Настроить `vite.config.ts`**: `root: web` (запуск из `web`), `plugins: [react()]`, `build.outDir: '../internal/webui/dist'`, `emptyOutDir: true`, плагин `closeBundle`, создающий `.gitkeep` в outDir; `server.proxy['/api'] = 'http://localhost:8080'`, `server.port: 5173`. `tsconfig.json`: strict, `jsx: react-jsx`, `moduleResolution: bundler`, `types: ["vite/client"]`.
- [ ] **Step 3: Падающие тесты `vectors.test.ts`**: одно направление; диагональ NE; сумма N+E нормализуется к модулю 1; speed умножает; zoom in+out = 0; `clampSpeed(0.01)=0.1`, `clampSpeed(5)=1`. Запустить `npm test` — упасть.
- [ ] **Step 4: Реализовать `vectors.ts`**, тесты зелёные.
- [ ] **Step 5: Реализовать `api.ts`, `hooks/useStatus.ts`, `hooks/usePtz.ts`**; `npm run typecheck` зелёный (компоненты появятся в Task 9).

Run: `npm test && npm run typecheck` (в `web/`, через `zsh -lc`)

---

### Task 9: Frontend — интерфейс, стили, сборка

**Files:**
- Create: `web/src/App.tsx`, `web/src/components/Viewfinder.tsx`, `web/src/components/PtzPanel.tsx`, `web/src/styles.css`
- Modify: `web/src/main.tsx`

**Interfaces:**
- `Viewfinder` props: `{status: Status | null, online: boolean, mode: string, session: number, streamError: boolean, onRetry(): void, onStreamError(): void, now: Date}`.
- `PtzPanel` props: `{ptz: PtzView | null, camera: CameraStatus | null, speed: number, onSpeedChange(v: number): void, controller: ReturnType<typeof usePtz>}`.
- Клавиатура и удержание — в `App.tsx`/`usePtz`, `speed` хранится в `App` (по умолчанию 0.6, диапазон 0.1–1.0).

- [ ] **Step 1: `App.tsx`**: `useStatus`, `usePtz`, состояние `speed`, `session`, `now` (тик 1 с); логика reconnect из спеки §3.8 (onError с бэкоффом 1/2/3 с; застой >3000 мс при `viewers>0` и mode `rtsp|snapshot`, не чаще раза в 3 с; ручной retry); keydown/keyup для стрелок, `+`/`=`, `-`, `h`/`Home`, `Space` с игнором полей ввода и auto-repeat; снятие удержаний на `blur`/`visibilitychange`/`pagehide`.
- [ ] **Step 2: `PtzPanel.tsx`** (стиль china-frontend, панель «02 Поворот и зум»): квадратная крестовина 3×3 из 8 кнопок с SVG-стрелками, подписи `aria-label` («Вверх-влево» и т.п.), `onPointerDown` → `setPointerCapture` + `press('pan:N', vec)`, `onPointerUp/onPointerCancel/onLostPointerCapture` → `release`; `onContextMenu={e=>e.preventDefault()}`; центральная тёмная кнопка «Стоп» (`controller.stop`); зум `+`/`−` (`press('zoom:in', {x:0,y:0,zoom:1})`); «Домой»; ползунок скорости (`<input type="range" min=0.1 max=1 step=0.05>` + подпись «Скорость 6/10»); телеметрия: при `ptz.telemetry` — `PAN/TILT/ZOOM` в моно, иначе «Камера не передаёт координаты»; факты о камере (модель, прошивка, серийный, адрес); `role="status"` для ошибок; подсказка клавиш; активные кнопки заливаются акцентом по `activeIds`.
- [ ] **Step 3: `Viewfinder.tsx`**: `<img key={session} src={`/api/stream.mjpg?session=${session}`} ... onError={onStreamError} onLoad={() => ...} alt="Прямой эфир с камеры">`; панель «01 Прямой эфир» с шапкой; чип режима и часы поверх кадра; состояния `idle`/`starting`/`offline`/ошибка/нет кадров, кнопка «Переподключить»; нижняя строка из трёх ячеек (источник, частота, зрители). Без декоративных уголков и «стеклянных» оверлеев.
- [ ] **Step 4: `styles.css`**: токены china-frontend (paper `#f3f0e8`, surface `#fbfaf6`, ink `#17191c`, accent `#17564c`, warn/bad только для состояния, stage `#111214`, радиус 2–3 px, без градиентов/теней/стекла); в `main.tsx` только `@fontsource/jetbrains-mono/400.css` и `500.css`; системный serif для заголовков и sans для интерфейса; липкая шапка, page-head, сетка 1240 px, панели, адаптив <1040px и <620px, `:focus-visible`, `prefers-reduced-motion`, `touch-action:none` на кнопках удержания, скрытие подсказки на `(hover: none)`.
- [ ] **Step 5: `npm run typecheck`, `npm test`, `npm run build`** — зелёные; `internal/webui/dist/index.html` и `assets/*` появились.

Run: `npm run build` (в `web/`, через `zsh -lc`)

---

### Task 10: Интеграция, реальная камера, браузерная проверка, README

**Files:**
- Create: `README.md`
- Create: `.env` (локально, не коммитить)
- Create (временно, вне репозитория): Playwright-скрипт и скриншоты в `/private/var/folders/.../T/opencode/`

- [ ] **Step 1: Собрать всё**: `make build` (frontend + Go); `go test -race ./...`; `go vet ./...`; `npm test`; `npm run typecheck`.
- [ ] **Step 2: Создать `.env`** с кредами камеры, `chmod 600`.
- [ ] **Step 3: Запустить `./bin/webcam`** в фоне; `curl /api/health`, `/api/status`; убедиться, что `video.mode` после подключения к `/api/stream.mjpg` становится `rtsp`, `fps > 0`; сохранить 2–3 JPEG-кадра из потока и открыть их (визуально видео то же, что у камеры).
- [ ] **Step 4: Проверить snapshot-режим**: запустить второй экземпляр на `:8081` с `VIDEO_MODE=snapshot`, проверить поток и `mode=snapshot`, `fps ~5–7`.
- [ ] **Step 5: Браузерная проверка Playwright**: установить `playwright-core` во временную папку (или использовать `npx`), запустить Chromium из кэша; открыть `http://localhost:8080`, дождаться `naturalWidth > 0`, проверить отображение статуса/времени/fps и отсутствие ошибок консоли; нажать и подержать «Вправо» 600 мс, затем отпустить; проверить, что нет ошибок в UI и кадр изменился/камера остановилась; нажать «Домой»; снять скриншоты desktop 1440×1000 и mobile 390×844; проверить, что после закрытия страницы через ~`IDLE_TIMEOUT` статус стал `idle` (новый запрос статуса без зрителя). При проблемах — исправить и повторить.
- [ ] **Step 6: Написать `README.md`** (на русском): описание, скриншот-ссылка при наличии, требования, конфиг-таблица, сборка/запуск, dev-режим, systemd-юнит, диагностика, безопасность (нет авторизации; пароль в `ps` у ffmpeg; не публиковать в интернет без прокси).
- [ ] **Step 7: Финальная проверка**: пересобрать `make build`, прогнать все тесты, убедиться, что в репозитории нет `.env`, `node_modules`, `bin/` в списке отслеживаемых (git отсутствует — проверить `ls`), и что в логах/статусе нет пароля. Остановить тестовые серверы.

Run: `make build && go test -race ./... && go vet ./... && (cd web && npm test && npm run typecheck)`

---

## Self-Review

- **Покрытие спеки:** §3.2→Task 1; §3.3–3.4→Task 2; §3.5 (ffmpeg, snapshot, hub, idle)→Task 3–4; §3.6→Task 2, 5; §3.7→Task 6; §3.8→Task 8–9; §3.9→Task 7, 10; §4–5→тесты в Task 1–6, 8 и ручная проверка в Task 10.
- **Плейсхолдеры:** отсутствуют; конкретные сигнатуры, имена полей JSON и команды указаны.
- **Согласованность имён:** `Subscribe() (<-chan []byte, func())`, `Status.LastFrameAgeMS *int64`, `ptz.View.Error/Telemetry`, `PTZ` интерфейс сервера совпадают с `ptz.Controller`; `Auth`-поля не фигурируют в API.
