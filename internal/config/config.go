// Package config loads webcam settings from .env and environment variables.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the validated runtime configuration.
type Config struct {
	HTTPAddr string

	CameraHost      string
	CameraOnvifPort int
	CameraRTSPPort  int
	CameraUser      string
	CameraPassword  string
	CameraRTSPURL   string

	VideoMode         string
	RTSPFallbackAfter time.Duration
	StreamFPS         int
	StreamWidth       int
	StreamJPEGQuality int
	SnapshotFPS       int
	StreamIdleTimeout time.Duration
	PTZMoveTTL        time.Duration
}

// Lookup resolves a configuration key.
type Lookup func(key string) (string, bool)

// Load reads dir/.env (if present) and overlays non-empty environment variables.
func Load(dir string) (Config, error) {
	dotenv, err := readDotEnv(filepath.Join(dir, ".env"))
	if err != nil {
		return Config{}, err
	}
	return FromLookup(func(key string) (string, bool) {
		if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
			return v, true
		}
		v, ok := dotenv[key]
		return v, ok
	})
}

// FromLookup builds a Config using only the provided lookup function.
func FromLookup(lookup Lookup) (Config, error) {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	getRaw := func(key, def string) string {
		if v, ok := lookup(key); ok && v != "" {
			return v
		}
		return def
	}
	getInt := func(key string, def int) (int, error) {
		raw := get(key, strconv.Itoa(def))
		n, err := strconv.Atoi(raw)
		if err != nil {
			return 0, fmt.Errorf("%s: ожидается целое число, получено %q", key, raw)
		}
		return n, nil
	}
	getDuration := func(key string, def time.Duration) (time.Duration, error) {
		raw := get(key, def.String())
		d, err := time.ParseDuration(raw)
		if err != nil {
			return 0, fmt.Errorf("%s: ожидается длительность вида 8s или 1500ms, получено %q", key, raw)
		}
		return d, nil
	}

	cfg := Config{
		HTTPAddr:          get("WEBCAM_HTTP_ADDR", ":8080"),
		CameraHost:        get("CAMERA_HOST", "192.168.0.25"),
		CameraUser:        get("CAMERA_USER", ""),
		CameraPassword:    getRaw("CAMERA_PASSWORD", ""),
		CameraRTSPURL:     get("CAMERA_RTSP_URL", ""),
		VideoMode:         get("VIDEO_MODE", "auto"),
		RTSPFallbackAfter: 0,
		StreamFPS:         0,
		StreamWidth:       0,
		StreamJPEGQuality: 0,
		SnapshotFPS:       0,
		StreamIdleTimeout: 0,
		PTZMoveTTL:        0,
	}

	var err error
	if cfg.CameraOnvifPort, err = getInt("CAMERA_ONVIF_PORT", 8899); err != nil {
		return Config{}, err
	}
	if cfg.CameraRTSPPort, err = getInt("CAMERA_RTSP_PORT", 554); err != nil {
		return Config{}, err
	}
	if cfg.RTSPFallbackAfter, err = getDuration("RTSP_FALLBACK_AFTER", 8*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.StreamFPS, err = getInt("STREAM_FPS", 10); err != nil {
		return Config{}, err
	}
	if cfg.StreamWidth, err = getInt("STREAM_WIDTH", 960); err != nil {
		return Config{}, err
	}
	if cfg.StreamJPEGQuality, err = getInt("STREAM_JPEG_QUALITY", 10); err != nil {
		return Config{}, err
	}
	if cfg.SnapshotFPS, err = getInt("SNAPSHOT_FPS", 6); err != nil {
		return Config{}, err
	}
	if cfg.StreamIdleTimeout, err = getDuration("STREAM_IDLE_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.PTZMoveTTL, err = getDuration("PTZ_MOVE_TTL", 1500*time.Millisecond); err != nil {
		return Config{}, err
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if c.CameraUser == "" {
		return errors.New("CAMERA_USER не задан (укажите в .env или окружении)")
	}
	if c.CameraPassword == "" {
		return errors.New("CAMERA_PASSWORD не задан (укажите в .env или окружении)")
	}
	if c.CameraHost == "" {
		return errors.New("CAMERA_HOST не может быть пустым")
	}
	if c.CameraOnvifPort < 1 || c.CameraOnvifPort > 65535 {
		return fmt.Errorf("CAMERA_ONVIF_PORT=%d вне диапазона 1..65535", c.CameraOnvifPort)
	}
	if c.CameraRTSPPort < 1 || c.CameraRTSPPort > 65535 {
		return fmt.Errorf("CAMERA_RTSP_PORT=%d вне диапазона 1..65535", c.CameraRTSPPort)
	}
	switch c.VideoMode {
	case "auto", "rtsp", "snapshot":
	default:
		return fmt.Errorf("VIDEO_MODE=%q: допустимо auto, rtsp или snapshot", c.VideoMode)
	}
	if c.StreamFPS < 1 || c.StreamFPS > 15 {
		return fmt.Errorf("STREAM_FPS=%d вне диапазона 1..15", c.StreamFPS)
	}
	if c.StreamWidth < 640 || c.StreamWidth > 1920 || c.StreamWidth%2 != 0 {
		return fmt.Errorf("STREAM_WIDTH=%d: нужно чётное число в диапазоне 640..1920", c.StreamWidth)
	}
	if c.StreamJPEGQuality < 2 || c.StreamJPEGQuality > 31 {
		return fmt.Errorf("STREAM_JPEG_QUALITY=%d вне диапазона 2..31", c.StreamJPEGQuality)
	}
	if c.SnapshotFPS < 1 || c.SnapshotFPS > 8 {
		return fmt.Errorf("SNAPSHOT_FPS=%d вне диапазона 1..8", c.SnapshotFPS)
	}
	if c.RTSPFallbackAfter <= 0 {
		return fmt.Errorf("RTSP_FALLBACK_AFTER=%s: должно быть больше нуля", c.RTSPFallbackAfter)
	}
	if c.StreamIdleTimeout <= 0 {
		return fmt.Errorf("STREAM_IDLE_TIMEOUT=%s: должно быть больше нуля", c.StreamIdleTimeout)
	}
	if c.PTZMoveTTL <= 0 {
		return fmt.Errorf("PTZ_MOVE_TTL=%s: должно быть больше нуля", c.PTZMoveTTL)
	}
	return nil
}

func readDotEnv(path string) (map[string]string, error) {
	values := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return values, nil
		}
		return nil, fmt.Errorf("не удалось открыть %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: ожидается строка KEY=VALUE", path, lineNo)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("%s:%d: пустое имя переменной", path, lineNo)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("чтение %s: %w", path, err)
	}
	return values, nil
}
