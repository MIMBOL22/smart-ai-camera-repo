package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"webcam/internal/ptz"
	"webcam/internal/video"
)

const maxMoveBody = 64 << 10

// safetyCommandContext detaches Stop/Home from the client connection: these
// commands are idempotent and must still reach the camera if the browser
// closes the page right after sending them.
func safetyCommandContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 8*time.Second)
}

var apiAllowedMethods = map[string]string{
	"/api/health":      http.MethodGet,
	"/api/status":      http.MethodGet,
	"/api/stream.mjpg": http.MethodGet,
	"/api/ptz/move":    http.MethodPost,
	"/api/ptz/stop":    http.MethodPost,
	"/api/ptz/home":    http.MethodPost,
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: msg})
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{OK: true})
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	info := s.cfg.CameraInfo
	resp := StatusResponse{
		Camera: CameraStatus{
			Host:         s.cfg.CameraHost,
			Manufacturer: info.Manufacturer,
			Model:        info.Model,
			Firmware:     info.FirmwareVersion,
			Serial:       info.SerialNumber,
		},
		Video: s.cfg.Streamer.Status(),
		PTZ:   s.cfg.PTZ.View(r.Context()),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "потоковая передача не поддерживается сервером")
		return
	}

	h := w.Header()
	h.Set("Content-Type", video.MJPEGContentType)
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate")
	h.Set("Pragma", "no-cache")
	// Connection is hop-by-hop and managed by net/http; setting it here is harmless.
	h.Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch, release := s.cfg.Streamer.Subscribe()
	defer release()

	if last, _ := s.cfg.Streamer.Hub().Last(); len(last) > 0 {
		if err := video.WriteMJPEGPart(w, last); err != nil {
			return
		}
		flusher.Flush()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case frame, ok := <-ch:
			if !ok {
				return
			}
			if len(frame) == 0 {
				continue
			}
			if err := video.WriteMJPEGPart(w, frame); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

type moveRequest struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

func (s *server) handleMove(w http.ResponseWriter, r *http.Request) {
	var req moveRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMoveBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "ожидается один JSON-объект")
		return
	}
	if err := s.cfg.PTZ.Move(r.Context(), req.X, req.Y, req.Zoom); err != nil {
		if errors.Is(err, ptz.ErrInvalidVector) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{OK: true})
}

func (s *server) handleStop(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := safetyCommandContext(r)
	defer cancel()
	if err := s.cfg.PTZ.Stop(ctx); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{OK: true})
}

func (s *server) handleHome(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := safetyCommandContext(r)
	defer cancel()
	if err := s.cfg.PTZ.Home(ctx); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{OK: true})
}

func (s *server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	if allow, known := apiAllowedMethods[r.URL.Path]; known {
		w.Header().Set("Allow", allow)
		writeError(w, http.StatusMethodNotAllowed, "метод не поддерживается")
		return
	}
	writeError(w, http.StatusNotFound, "не найдено")
}
