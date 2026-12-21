package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"webcam/internal/onvif"
	"webcam/internal/ptz"
	"webcam/internal/video"
)

type fakePTZDriver struct {
	mu        sync.Mutex
	moves     [][3]float64
	stops     int
	homes     int
	sawStop   error
	sawHome   error
	moveErr   error
	stopErr   error
	homeErr   error
	status    onvif.PTZStatus
	statusErr error
}

func (f *fakePTZDriver) Move(_ context.Context, x, y, zoom float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, [3]float64{x, y, zoom})
	return f.moveErr
}
func (f *fakePTZDriver) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.sawStop = ctx.Err()
	return f.stopErr
}
func (f *fakePTZDriver) Home(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.homes++
	f.sawHome = ctx.Err()
	return f.homeErr
}
func (f *fakePTZDriver) Status(context.Context) (onvif.PTZStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, f.statusErr
}
func (f *fakePTZDriver) set(fn func(*fakePTZDriver)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}
func (f *fakePTZDriver) counts() (moves [][3]float64, stops, homes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][3]float64(nil), f.moves...), f.stops, f.homes
}

type testSource struct {
	name string
	run  func(ctx context.Context, publish func([]byte)) error
}

func (s *testSource) Name() string { return s.name }
func (s *testSource) Run(ctx context.Context, publish func([]byte)) error {
	return s.run(ctx, publish)
}

func testJPEG() []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
}

func testStatic() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><html><body>INDEX</body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('app')")},
	}
}

type testEnv struct {
	handler  http.Handler
	streamer *video.Streamer
	driver   *fakePTZDriver
}

func newTestEnv(t *testing.T, static fstest.MapFS, configureDriver func(*fakePTZDriver)) *testEnv {
	t.Helper()
	driver := &fakePTZDriver{}
	if configureDriver != nil {
		configureDriver(driver)
	}
	streamer := video.NewStreamer(video.StreamerConfig{
		Mode:         "snapshot",
		IdleTimeout:  150 * time.Millisecond,
		RestartDelay: 15 * time.Millisecond,
		SnapshotFactory: func() video.Source {
			return &testSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				for {
					publish(testJPEG())
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-ticker.C:
					}
				}
			}}
		},
		Logf: func(string, ...any) {},
	})
	t.Cleanup(streamer.Close)
	ctrl := ptz.NewController(driver, 10*time.Second, nil)
	t.Cleanup(func() { _ = ctrl.Stop(context.Background()) })
	if static == nil {
		static = testStatic()
	}
	h := New(Config{
		CameraHost: "192.168.0.25",
		CameraInfo: onvif.DeviceInfo{Manufacturer: "H264", Model: "XM530", FirmwareVersion: "V5.00", SerialNumber: "SN123"},
		Streamer:   streamer,
		PTZ:        ctrl,
		Static:     static,
		Logf:       func(string, ...any) {},
	})
	return &testEnv{handler: h, streamer: streamer, driver: driver}
}

func doRequest(t *testing.T, h http.Handler, method, target, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealth(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	rec := doRequest(t, env.handler, http.MethodGet, "/api/health", "", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("health: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
}

func TestStatusResponseShapeAndTelemetryLatch(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	rec := doRequest(t, env.handler, http.MethodGet, "/api/status", "", "")
	if rec.Code != 200 {
		t.Fatalf("status code = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp StatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode status: %v (%s)", err, rec.Body.String())
	}
	if resp.Camera.Host != "192.168.0.25" || resp.Camera.Model != "XM530" || resp.Camera.Firmware != "V5.00" || resp.Camera.Serial != "SN123" || resp.Camera.Manufacturer != "H264" {
		t.Fatalf("camera = %+v", resp.Camera)
	}
	if resp.Video.Mode != "idle" || resp.Video.ConfiguredMode != "snapshot" || resp.Video.Viewers != 0 || resp.Video.LastFrameAgeMS != nil {
		t.Fatalf("video = %+v", resp.Video)
	}
	if resp.PTZ.Telemetry || resp.PTZ.Error != "" {
		t.Fatalf("ptz = %+v", resp.PTZ)
	}

	env.driver.set(func(f *fakePTZDriver) { f.status = onvif.PTZStatus{Pan: 0.25, Tilt: -0.5, Zoom: 0.75} })
	time.Sleep(1100 * time.Millisecond)
	resp = getStatus(t, env.handler)
	if !resp.PTZ.Telemetry || resp.PTZ.Pan != 0.25 || resp.PTZ.Tilt != -0.5 || resp.PTZ.Zoom != 0.75 {
		t.Fatalf("ptz after nonzero = %+v", resp.PTZ)
	}

	env.driver.set(func(f *fakePTZDriver) { f.status = onvif.PTZStatus{} })
	time.Sleep(1100 * time.Millisecond)
	resp = getStatus(t, env.handler)
	if !resp.PTZ.Telemetry {
		t.Fatalf("telemetry latch lost: %+v", resp.PTZ)
	}
}

func getStatus(t *testing.T, h http.Handler) StatusResponse {
	t.Helper()
	rec := doRequest(t, h, http.MethodGet, "/api/status", "", "")
	if rec.Code != 200 {
		t.Fatalf("status code = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp StatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode status: %v (%s)", err, rec.Body.String())
	}
	return resp
}

func TestStreamMJPEGHeadersAndFrames(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	ts := httptest.NewServer(env.handler)
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/stream.mjpg", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("stream status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != video.MJPEGContentType {
		t.Fatalf("Content-Type = %q, want %q", ct, video.MJPEGContentType)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if pragma := resp.Header.Get("Pragma"); pragma != "no-cache" {
		t.Fatalf("Pragma = %q", pragma)
	}
	if nosniff := resp.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", nosniff)
	}

	br := bufio.NewReader(resp.Body)
	readPart := func() []byte {
		t.Helper()
		boundary, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read boundary: %v", err)
		}
		if boundary != "--frame\r\n" {
			t.Fatalf("boundary = %q", boundary)
		}
		ctLine, _ := br.ReadString('\n')
		if ctLine != "Content-Type: image/jpeg\r\n" {
			t.Fatalf("part content-type = %q", ctLine)
		}
		clLine, err := br.ReadString('\n')
		if err != nil || !strings.HasPrefix(clLine, "Content-Length: ") {
			t.Fatalf("part content-length line = %q err=%v", clLine, err)
		}
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(clLine), "Content-Length: %d", &n); err != nil {
			t.Fatalf("parse content-length: %v", err)
		}
		blank, _ := br.ReadString('\n')
		if blank != "\r\n" {
			t.Fatalf("blank line = %q", blank)
		}
		jpeg := make([]byte, n)
		if _, err := io.ReadFull(br, jpeg); err != nil {
			t.Fatalf("read jpeg: %v", err)
		}
		if !bytes.Equal(jpeg, testJPEG()) {
			t.Fatalf("unexpected jpeg: %x", jpeg)
		}
		trailer := make([]byte, 2)
		if _, err := io.ReadFull(br, trailer); err != nil || string(trailer) != "\r\n" {
			t.Fatalf("trailer = %q err=%v", trailer, err)
		}
		return jpeg
	}
	readPart()
	readPart()

	// Wait until the server sees the viewer and is streaming.
	deadline := time.Now().Add(2 * time.Second)
	for {
		st := getStatus(t, env.handler)
		if st.Video.Viewers == 1 && st.Video.Mode == "snapshot" && st.Video.LastFrameAgeMS != nil && st.Video.FPS > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("video status while streaming = %+v", st.Video)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	resp.Body.Close()
	deadline = time.Now().Add(2 * time.Second)
	for {
		st := getStatus(t, env.handler)
		if st.Video.Viewers == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("viewers did not drop to 0: %+v", st.Video)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPTZMoveValidationAndSuccess(t *testing.T) {
	env := newTestEnv(t, nil, nil)

	rec := doRequest(t, env.handler, http.MethodPost, "/api/ptz/move", `{"x":0.6,"y":0.0,"zoom":0.0}`, "application/json")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("move: code=%d body=%q", rec.Code, rec.Body.String())
	}
	moves, _, _ := env.driver.counts()
	if len(moves) != 1 || moves[0] != [3]float64{0.6, 0, 0} {
		t.Fatalf("driver moves = %+v", moves)
	}

	badBodies := []string{
		``,
		`not json`,
		`{"x":0,"y":0,"zoom":0}`,
		`{"x":2,"y":0,"zoom":0}`,
		`{"x":0.5,"y":0,"zoom":0,"speed":1}`,
		`{"x":"0.5"}`,
		`{"x":0.5}{"x":0.5}`,
		`null`,
	}
	for _, body := range badBodies {
		rec := doRequest(t, env.handler, http.MethodPost, "/api/ptz/move", body, "application/json")
		if rec.Code != 400 {
			t.Errorf("body %q: code = %d, want 400 (resp=%s)", body, rec.Code, rec.Body.String())
		}
		var e struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error == "" {
			t.Errorf("body %q: error json = %q", body, rec.Body.String())
		}
	}
	if moves, _, _ := env.driver.counts(); len(moves) != 1 {
		t.Fatalf("invalid requests reached driver: %+v", moves)
	}
}

func TestPTZMoveStopHomeDriverErrors(t *testing.T) {
	env := newTestEnv(t, nil, nil)
	env.driver.set(func(f *fakePTZDriver) {
		f.moveErr = errors.New("camera busy")
		f.stopErr = errors.New("stop failed")
		f.homeErr = errors.New("home failed")
	})

	rec := doRequest(t, env.handler, http.MethodPost, "/api/ptz/move", `{"x":0.5,"y":0,"zoom":0}`, "application/json")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "camera busy") {
		t.Fatalf("move error: code=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, env.handler, http.MethodPost, "/api/ptz/stop", "", "")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "stop failed") {
		t.Fatalf("stop error: code=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, env.handler, http.MethodPost, "/api/ptz/home", "", "")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "home failed") {
		t.Fatalf("home error: code=%d body=%q", rec.Code, rec.Body.String())
	}

	env.driver.set(func(f *fakePTZDriver) { f.moveErr, f.stopErr, f.homeErr = nil, nil, nil })
	rec = doRequest(t, env.handler, http.MethodPost, "/api/ptz/stop", "", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("stop: code=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, env.handler, http.MethodPost, "/api/ptz/home", "", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("home: code=%d body=%q", rec.Code, rec.Body.String())
	}
	_, stops, homes := env.driver.counts()
	if stops != 2 || homes != 2 {
		t.Fatalf("driver stops=%d homes=%d, want 2/2", stops, homes)
	}
}

func TestAPINotFoundAndMethodNotAllowed(t *testing.T) {
	env := newTestEnv(t, nil, nil)

	rec := doRequest(t, env.handler, http.MethodGet, "/api/nope", "", "")
	if rec.Code != 404 {
		t.Fatalf("unknown api code = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("404 content-type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("404 body = %q", rec.Body.String())
	}

	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPost, "/api/status", "GET"},
		{http.MethodDelete, "/api/ptz/move", "POST"},
		{http.MethodGet, "/api/ptz/stop", "POST"},
		{http.MethodPost, "/api/health", "GET"},
	} {
		rec := doRequest(t, env.handler, tc.method, tc.path, "", "")
		if rec.Code != 405 {
			t.Errorf("%s %s: code = %d, want 405", tc.method, tc.path, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != tc.allow {
			t.Errorf("%s %s: Allow = %q, want %q", tc.method, tc.path, allow, tc.allow)
		}
	}
}

func TestStaticFilesSPAFallbackAndHeaders(t *testing.T) {
	env := newTestEnv(t, nil, nil)

	rec := doRequest(t, env.handler, http.MethodGet, "/", "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX") {
		t.Fatalf("GET /: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("index content-type = %q", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("security headers = %v", rec.Header())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("index Cache-Control = %q", cc)
	}

	rec = doRequest(t, env.handler, http.MethodGet, "/some/spa/path", "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX") {
		t.Fatalf("SPA fallback: code=%d body=%q", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, env.handler, http.MethodGet, "/assets/app.js", "", "")
	if rec.Code != 200 || rec.Body.String() != "console.log('app')" {
		t.Fatalf("asset: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("asset content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("asset Cache-Control = %q", cc)
	}

	rec = doRequest(t, env.handler, http.MethodGet, "/assets/missing.js", "", "")
	if rec.Code != 404 {
		t.Fatalf("missing asset code = %d", rec.Code)
	}
	rec = doRequest(t, env.handler, http.MethodPost, "/", "", "")
	if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /: code=%d allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = doRequest(t, env.handler, http.MethodGet, "/%2e%2e/%2e%2e/go.mod", "", "")
	if rec.Code == 200 && strings.Contains(rec.Body.String(), "module webcam") {
		t.Fatal("path traversal leaked go.mod")
	}
}

func TestStopAndHomeUseDetachedContext(t *testing.T) {
	env := newTestEnv(t, nil, nil)

	for _, tc := range []struct {
		path string
		home bool
	}{
		{"/api/ptz/stop", false},
		{"/api/ptz/home", true},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s with canceled client context: code=%d body=%q", tc.path, rec.Code, rec.Body.String())
		}
	}

	env.driver.mu.Lock()
	sawStop, sawHome := env.driver.sawStop, env.driver.sawHome
	env.driver.mu.Unlock()
	if sawStop != nil {
		t.Fatalf("Stop received a canceled context: %v", sawStop)
	}
	if sawHome != nil {
		t.Fatalf("Home received a canceled context: %v", sawHome)
	}
}

func TestStaticMissingIndexReturns503(t *testing.T) {
	env := newTestEnv(t, fstest.MapFS{}, nil)
	rec := doRequest(t, env.handler, http.MethodGet, "/", "", "")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "Фронтенд не собран") {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
}
