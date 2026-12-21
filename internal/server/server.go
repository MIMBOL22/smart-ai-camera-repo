// Package server exposes the JSON API, the MJPEG stream and the embedded UI.
package server

import (
	"context"
	"io/fs"
	"log"
	"net/http"
	"time"

	"webcam/internal/onvif"
	"webcam/internal/ptz"
	"webcam/internal/video"
)

// PTZ is the PTZ surface required by HTTP handlers.
type PTZ interface {
	Move(ctx context.Context, x, y, zoom float64) error
	Stop(ctx context.Context) error
	Home(ctx context.Context) error
	View(ctx context.Context) ptz.View
}

// Config contains all server dependencies.
type Config struct {
	CameraHost string
	CameraInfo onvif.DeviceInfo
	Streamer   *video.Streamer
	PTZ        PTZ
	Static     fs.FS
	Logf       func(format string, args ...any)
}

// CameraStatus is the camera section of GET /api/status.
type CameraStatus struct {
	Host         string `json:"host"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Firmware     string `json:"firmware"`
	Serial       string `json:"serial"`
}

// StatusResponse is the JSON body of GET /api/status.
type StatusResponse struct {
	Camera CameraStatus `json:"camera"`
	Video  video.Status `json:"video"`
	PTZ    ptz.View     `json:"ptz"`
}

type server struct {
	cfg  Config
	logf func(format string, args ...any)
}

// New builds the HTTP handler for the API, MJPEG stream and static UI.
func New(cfg Config) http.Handler {
	logf := cfg.Logf
	if logf == nil {
		logf = log.Printf
	}
	s := &server{cfg: cfg, logf: logf}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/stream.mjpg", s.handleStream)
	mux.HandleFunc("POST /api/ptz/move", s.handleMove)
	mux.HandleFunc("POST /api/ptz/stop", s.handleStop)
	mux.HandleFunc("POST /api/ptz/home", s.handleHome)
	// Method mismatches for known API paths and unknown /api/* both land here.
	mux.HandleFunc("/api/", s.handleAPINotFound)
	mux.HandleFunc("/", s.handleStatic)

	return s.withLogging(mux)
}

func (s *server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		sw.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(sw, r)
		code := sw.status
		if code == 0 {
			code = http.StatusOK
		}
		s.logf("%s %s -> %d (%s)", r.Method, r.URL.Path, code, time.Since(start).Round(time.Millisecond))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// Flush forwards to the underlying ResponseWriter so MJPEG parts are sent
// immediately.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the original ResponseWriter.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

var _ http.Flusher = (*statusWriter)(nil)
