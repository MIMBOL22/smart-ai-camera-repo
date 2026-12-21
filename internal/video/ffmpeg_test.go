package video

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFFmpegArgs(t *testing.T) {
	src := NewFFmpegSource(FFmpegOptions{
		URL:     "rtsp://u:p@host/stream",
		FPS:     8,
		Width:   800,
		Quality: 12,
	})
	args := strings.Join(src.Args(), " ")
	for _, want := range []string{
		"-hide_banner", "-loglevel error", "-nostdin",
		"-rtsp_transport tcp", "-i rtsp://u:p@host/stream",
		"-an", "-sn", "-dn",
		"-vf fps=8,scale=800:-2",
		"-c:v mjpeg", "-q:v 12",
		"-f mjpeg pipe:1",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("args missing %q\n%s", want, args)
		}
	}
}

func TestFFmpegSourceTimesOutOnFirstFrameAndRedactsPassword(t *testing.T) {
	url := "rtsp://tester:test-secret-42@192.168.0.25:554/user=tester_password=test-secret-42_channel=0_stream=0.sdp?real_stream"
	src := NewFFmpegSource(FFmpegOptions{
		URL:               url,
		FPS:               10,
		Width:             960,
		Quality:           10,
		FirstFrameTimeout: 80 * time.Millisecond,
		StallTimeout:      time.Second,
		Command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, "sleep", "5")
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := src.Run(ctx, func([]byte) {})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "не получил кадр") || !strings.Contains(err.Error(), "80ms") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), "test-secret-42") {
		t.Fatalf("error leaks password: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("timeout took too long: %v", time.Since(start))
	}
}

func TestFFmpegSourcePublishesFrameThenDetectsStall(t *testing.T) {
	dir := t.TempDir()
	jpegPath := filepath.Join(dir, "frame.jpg")
	if err := os.WriteFile(jpegPath, validJPEG(), 0o600); err != nil {
		t.Fatal(err)
	}
	src := NewFFmpegSource(FFmpegOptions{
		URL:               "rtsp://u:p@host/stream",
		FPS:               10,
		Width:             960,
		Quality:           10,
		FirstFrameTimeout: 2 * time.Second,
		StallTimeout:      150 * time.Millisecond,
		Command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, "sh", "-c", "cat '"+jpegPath+"'; sleep 5")
		},
	})
	frames := make(chan []byte, 4)
	done := make(chan error, 1)
	go func() {
		done <- src.Run(context.Background(), func(b []byte) {
			frames <- append([]byte(nil), b...)
		})
	}()

	select {
	case f := <-frames:
		if string(f) != string(validJPEG()) {
			t.Fatalf("frame = %x", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for frame")
	}

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "не получал кадры") {
			t.Fatalf("Run err = %v, want stall error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not detect stall")
	}
}

func TestFFmpegSourceReportsProcessFailure(t *testing.T) {
	src := NewFFmpegSource(FFmpegOptions{
		URL:               "rtsp://u:topsecret@host/stream",
		FPS:               10,
		Width:             960,
		Quality:           10,
		FirstFrameTimeout: time.Second,
		StallTimeout:      time.Second,
		Command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, "sh", "-c", "echo 'failed rtsp://u:topsecret@host/stream' >&2; exit 1")
		},
	})
	err := src.Run(context.Background(), func([]byte) {})
	if err == nil {
		t.Fatal("expected process error")
	}
	if !strings.Contains(err.Error(), "ffmpeg завершился") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("error leaks password: %v", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Fatalf("error should contain redacted URL: %v", err)
	}
}
