package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestFromLookupDefaults(t *testing.T) {
	cfg, err := FromLookup(lookupFrom(map[string]string{
		"CAMERA_USER":     "tester",
		"CAMERA_PASSWORD": "secret",
	}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	checks := []struct {
		name      string
		got, want any
	}{
		{"HTTPAddr", cfg.HTTPAddr, ":8080"},
		{"CameraHost", cfg.CameraHost, "192.168.0.25"},
		{"CameraOnvifPort", cfg.CameraOnvifPort, 8899},
		{"CameraRTSPPort", cfg.CameraRTSPPort, 554},
		{"VideoMode", cfg.VideoMode, "auto"},
		{"RTSPFallbackAfter", cfg.RTSPFallbackAfter, 8 * time.Second},
		{"StreamFPS", cfg.StreamFPS, 10},
		{"StreamWidth", cfg.StreamWidth, 960},
		{"StreamJPEGQuality", cfg.StreamJPEGQuality, 10},
		{"SnapshotFPS", cfg.SnapshotFPS, 6},
		{"StreamIdleTimeout", cfg.StreamIdleTimeout, 10 * time.Second},
		{"PTZMoveTTL", cfg.PTZMoveTTL, 1500 * time.Millisecond},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestFromLookupOverrides(t *testing.T) {
	cfg, err := FromLookup(lookupFrom(map[string]string{
		"WEBCAM_HTTP_ADDR":    "127.0.0.1:9000",
		"CAMERA_HOST":         "10.0.0.5",
		"CAMERA_ONVIF_PORT":   "8000",
		"CAMERA_RTSP_PORT":    "8554",
		"CAMERA_USER":         "u",
		"CAMERA_PASSWORD":     "p",
		"CAMERA_RTSP_URL":     " rtsp://example/live ",
		"VIDEO_MODE":          "snapshot",
		"RTSP_FALLBACK_AFTER": "3s",
		"STREAM_FPS":          "7",
		"STREAM_WIDTH":        "800",
		"STREAM_JPEG_QUALITY": "12",
		"SNAPSHOT_FPS":        "4",
		"STREAM_IDLE_TIMEOUT": "20s",
		"PTZ_MOVE_TTL":        "2s",
	}))
	if err != nil {
		t.Fatalf("FromLookup: %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" || cfg.CameraHost != "10.0.0.5" || cfg.CameraOnvifPort != 8000 || cfg.CameraRTSPPort != 8554 {
		t.Errorf("address overrides not applied: %+v", cfg)
	}
	if cfg.CameraRTSPURL != "rtsp://example/live" {
		t.Errorf("CameraRTSPURL = %q", cfg.CameraRTSPURL)
	}
	if cfg.VideoMode != "snapshot" || cfg.RTSPFallbackAfter != 3*time.Second || cfg.StreamFPS != 7 || cfg.StreamWidth != 800 || cfg.StreamJPEGQuality != 12 || cfg.SnapshotFPS != 4 || cfg.StreamIdleTimeout != 20*time.Second || cfg.PTZMoveTTL != 2*time.Second {
		t.Errorf("value overrides not applied: %+v", cfg)
	}
}

func TestFromLookupValidation(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{"CAMERA_USER": "u", "CAMERA_PASSWORD": "p"}
	}
	cases := []struct {
		name    string
		mutate  func(map[string]string)
		wantSub string
	}{
		{"missing user", func(m map[string]string) { delete(m, "CAMERA_USER") }, "CAMERA_USER"},
		{"missing password", func(m map[string]string) { delete(m, "CAMERA_PASSWORD") }, "CAMERA_PASSWORD"},
		{"bad mode", func(m map[string]string) { m["VIDEO_MODE"] = "hls" }, "VIDEO_MODE"},
		{"onvif port zero", func(m map[string]string) { m["CAMERA_ONVIF_PORT"] = "0" }, "CAMERA_ONVIF_PORT"},
		{"rtsp port too big", func(m map[string]string) { m["CAMERA_RTSP_PORT"] = "70000" }, "CAMERA_RTSP_PORT"},
		{"fps too high", func(m map[string]string) { m["STREAM_FPS"] = "16" }, "STREAM_FPS"},
		{"width odd", func(m map[string]string) { m["STREAM_WIDTH"] = "961" }, "STREAM_WIDTH"},
		{"width too small", func(m map[string]string) { m["STREAM_WIDTH"] = "320" }, "STREAM_WIDTH"},
		{"width too big", func(m map[string]string) { m["STREAM_WIDTH"] = "1922" }, "STREAM_WIDTH"},
		{"quality too low", func(m map[string]string) { m["STREAM_JPEG_QUALITY"] = "1" }, "STREAM_JPEG_QUALITY"},
		{"snapshot fps too high", func(m map[string]string) { m["SNAPSHOT_FPS"] = "9" }, "SNAPSHOT_FPS"},
		{"fallback zero", func(m map[string]string) { m["RTSP_FALLBACK_AFTER"] = "0s" }, "RTSP_FALLBACK_AFTER"},
		{"idle bad", func(m map[string]string) { m["STREAM_IDLE_TIMEOUT"] = "soon" }, "STREAM_IDLE_TIMEOUT"},
		{"ptz ttl negative", func(m map[string]string) { m["PTZ_MOVE_TTL"] = "-1s" }, "PTZ_MOVE_TTL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := base()
			tc.mutate(m)
			_, err := FromLookup(lookupFrom(m))
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not mention %s", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestLoadEnvOverridesDotEnv(t *testing.T) {
	dir := t.TempDir()
	envFile := "CAMERA_HOST=10.1.1.1\nCAMERA_USER=dotenv-user\nCAMERA_PASSWORD='dot env pass'\nexport VIDEO_MODE=rtsp\n# comment\nCAMERA_RTSP_URL=\"rtsp://x/y\"\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(envFile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAMERA_HOST", "10.2.2.2")
	t.Setenv("CAMERA_USER", "")

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.CameraHost != "10.2.2.2" {
		t.Errorf("env must override .env, host = %q", cfg.CameraHost)
	}
	if cfg.CameraUser != "dotenv-user" || cfg.CameraPassword != "dot env pass" {
		t.Errorf("dotenv values = %q / %q", cfg.CameraUser, cfg.CameraPassword)
	}
	if cfg.VideoMode != "rtsp" || cfg.CameraRTSPURL != "rtsp://x/y" {
		t.Errorf("dotenv parsing failed: mode=%q url=%q", cfg.VideoMode, cfg.CameraRTSPURL)
	}
}

func TestLoadMissingDotEnv(t *testing.T) {
	t.Setenv("CAMERA_USER", "u")
	t.Setenv("CAMERA_PASSWORD", "p")
	if _, err := Load(t.TempDir()); err != nil {
		t.Fatalf("missing .env must not be an error: %v", err)
	}
}

func TestLoadMalformedDotEnv(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("NOT A VALID LINE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("expected malformed .env error")
	}
}
