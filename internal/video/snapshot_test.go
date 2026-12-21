package video

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func validJPEG() []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
}

func TestSnapshotSourceFetchesFramesWithBasicAuth(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		user, pass, ok := r.BasicAuth()
		if !ok || user != "tester" || pass != "test-secret-42" {
			t.Errorf("basic auth = %q/%q ok=%v", user, pass, ok)
		}
		if r.URL.Path != "/webcapture.jpg" || r.URL.Query().Get("command") != "snap" || r.URL.Query().Get("channel") != "0" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(validJPEG())
	}))
	defer srv.Close()

	src := NewSnapshotSource(SnapshotOptions{
		BaseURL: srv.URL, User: "tester", Pass: "test-secret-42", FPS: 25, StallTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := make(chan []byte, 10)
	done := make(chan error, 1)
	go func() {
		done <- src.Run(ctx, func(b []byte) {
			frames <- append([]byte(nil), b...)
		})
	}()

	for i := 0; i < 2; i++ {
		select {
		case f := <-frames:
			if string(f) != string(validJPEG()) {
				t.Fatalf("frame = %x", f)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for frame %d", i)
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	if requests.Load() == 0 {
		t.Fatal("no requests were made")
	}
}

func TestSnapshotSourceFailsAfterStall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "camera busy", http.StatusInternalServerError)
	}))
	defer srv.Close()

	src := NewSnapshotSource(SnapshotOptions{BaseURL: srv.URL, User: "u", Pass: "p", FPS: 25, StallTimeout: 80 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := src.Run(ctx, func([]byte) { t.Error("unexpected frame") })
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "снимки недоступны") || !strings.Contains(err.Error(), "500") {
		t.Fatalf("unexpected error: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("stall detection took too long: %v", time.Since(start))
	}
}

func TestSnapshotSourceRejectsInvalidResponses(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        []byte
		wantSub     string
	}{
		{"not jpeg", "image/jpeg", []byte("hello world"), "JPEG"},
		{"wrong content type", "text/plain", validJPEG(), "Content-Type"},
		{"empty", "image/jpeg", nil, "пуст"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.Write(tc.body)
			}))
			defer srv.Close()

			src := NewSnapshotSource(SnapshotOptions{BaseURL: srv.URL, User: "u", Pass: "p", FPS: 25, StallTimeout: 60 * time.Millisecond})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := src.Run(ctx, func([]byte) { t.Error("unexpected frame") })
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err, tc.wantSub)
			}
		})
	}
}
