package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeSource struct {
	name string
	run  func(ctx context.Context, publish func([]byte)) error
}

func (f *fakeSource) Name() string { return f.name }
func (f *fakeSource) Run(ctx context.Context, publish func([]byte)) error {
	return f.run(ctx, publish)
}

func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func testStreamerConfig(mode string) StreamerConfig {
	return StreamerConfig{
		Mode:              mode,
		FallbackAfter:     120 * time.Millisecond,
		IdleTimeout:       80 * time.Millisecond,
		RestartDelay:      20 * time.Millisecond,
		FirstFrameTimeout: 120 * time.Millisecond,
		StallTimeout:      500 * time.Millisecond,
		Logf:              func(string, ...any) {},
	}
}

func TestStreamerAutoFallsBackToSnapshotWhenRTSPFails(t *testing.T) {
	cfg := testStreamerConfig("auto")
	var snapshotStarted atomic.Int32
	cfg.RTSPFactory = func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
		return &fakeSource{name: "rtsp", run: func(ctx context.Context, publish func([]byte)) error {
			return errors.New("rtsp failed")
		}}, nil
	}
	cfg.SnapshotFactory = func() Source {
		snapshotStarted.Add(1)
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			publish(validJPEG())
			<-ctx.Done()
			return ctx.Err()
		}}
	}
	s := NewStreamer(cfg)
	defer s.Close()

	ch, release := s.Subscribe()
	defer release()
	select {
	case f := <-ch:
		if !bytes.Equal(f, validJPEG()) {
			t.Fatalf("unexpected frame %x", f)
		}
	case <-time.After(time.Second):
		t.Fatal("no frame from snapshot fallback")
	}
	eventually(t, time.Second, "mode snapshot", func() bool {
		st := s.Status()
		return st.Mode == "snapshot" && st.ConfiguredMode == "auto" && st.Error == "" && st.Viewers == 1
	})
	if snapshotStarted.Load() != 1 {
		t.Fatalf("snapshot factory calls = %d", snapshotStarted.Load())
	}
	if st := s.Status(); st.LastFrameAgeMS == nil || *st.LastFrameAgeMS < 0 {
		t.Fatalf("last_frame_age_ms = %v", st.LastFrameAgeMS)
	}
}

func TestStreamerAutoUsesRTSPWhenFrameArrives(t *testing.T) {
	cfg := testStreamerConfig("auto")
	cfg.FallbackAfter = 2 * time.Second // snapshot must not win
	var snapshotCalls atomic.Int32
	cfg.RTSPFactory = func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
		if firstFrameTimeout != 2*time.Second {
			t.Errorf("firstFrameTimeout = %v, want FallbackAfter", firstFrameTimeout)
		}
		return &fakeSource{name: "rtsp", run: func(ctx context.Context, publish func([]byte)) error {
			publish([]byte("rtsp-frame"))
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}
	cfg.SnapshotFactory = func() Source {
		snapshotCalls.Add(1)
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			publish([]byte("snapshot-frame"))
			<-ctx.Done()
			return ctx.Err()
		}}
	}
	s := NewStreamer(cfg)
	defer s.Close()

	ch, release := s.Subscribe()
	defer release()
	select {
	case f := <-ch:
		if string(f) != "rtsp-frame" {
			t.Fatalf("frame = %q", f)
		}
	case <-time.After(time.Second):
		t.Fatal("no RTSP frame")
	}
	eventually(t, time.Second, "mode rtsp", func() bool {
		st := s.Status()
		return st.Mode == "rtsp" && st.Error == ""
	})
	if snapshotCalls.Load() != 0 {
		t.Fatalf("snapshot factory called %d times", snapshotCalls.Load())
	}
}

func TestStreamerAutoFallsBackWhenRTSPIsSilent(t *testing.T) {
	cfg := testStreamerConfig("auto")
	cfg.FallbackAfter = 60 * time.Millisecond
	cfg.StallTimeout = 2 * time.Second
	rtspCtxCanceled := make(chan struct{})
	cfg.RTSPFactory = func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
		return &fakeSource{name: "rtsp", run: func(ctx context.Context, publish func([]byte)) error {
			defer close(rtspCtxCanceled)
			<-ctx.Done()
			return ctx.Err()
		}}, nil
	}
	cfg.SnapshotFactory = func() Source {
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			publish([]byte("snapshot-frame"))
			<-ctx.Done()
			return ctx.Err()
		}}
	}
	// Simulate FFmpegSource's first-frame timeout in the fake factory.
	innerFactory := cfg.RTSPFactory
	cfg.RTSPFactory = func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
		src, _ := innerFactory(ctx, firstFrameTimeout)
		return &fakeSource{name: "rtsp", run: func(ctx context.Context, publish func([]byte)) error {
			tctx, cancel := context.WithTimeout(ctx, firstFrameTimeout)
			defer cancel()
			return src.Run(tctx, publish)
		}}, nil
	}

	s := NewStreamer(cfg)
	defer s.Close()
	ch, release := s.Subscribe()
	defer release()
	select {
	case f := <-ch:
		if string(f) != "snapshot-frame" {
			t.Fatalf("frame = %q", f)
		}
	case <-time.After(time.Second):
		t.Fatal("no fallback frame")
	}
	eventually(t, time.Second, "mode snapshot", func() bool { return s.Status().Mode == "snapshot" })
}

func TestStreamerRTSPModeRestartsSource(t *testing.T) {
	cfg := testStreamerConfig("rtsp")
	var calls atomic.Int32
	var mu sync.Mutex
	var ctxErrs []error
	cfg.RTSPFactory = func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
		if firstFrameTimeout != cfg.FirstFrameTimeout {
			t.Errorf("firstFrameTimeout = %v, want FirstFrameTimeout", firstFrameTimeout)
		}
		n := calls.Add(1)
		return &fakeSource{name: "rtsp", run: func(ctx context.Context, publish func([]byte)) error {
			publish([]byte(fmt.Sprintf("frame-%d", n)))
			time.Sleep(10 * time.Millisecond)
			if ctx.Err() != nil {
				mu.Lock()
				ctxErrs = append(ctxErrs, ctx.Err())
				mu.Unlock()
			}
			return errors.New("camera dropped")
		}}, nil
	}
	cfg.SnapshotFactory = func() Source {
		t.Error("snapshot must not be used in rtsp mode")
		return nil
	}
	s := NewStreamer(cfg)
	defer s.Close()

	ch, release := s.Subscribe()
	defer release()
	eventually(t, 2*time.Second, "two RTSP attempts", func() bool { return calls.Load() >= 2 })
	<-ch
	eventually(t, time.Second, "fps reported", func() bool {
		st := s.Status()
		return st.Mode == "rtsp" && st.FPS > 0 && st.LastFrameAgeMS != nil
	})
	if calls.Load() < 2 {
		t.Fatalf("factory calls = %d", calls.Load())
	}
}

func TestStreamerSnapshotModeGoesOfflineAndRetries(t *testing.T) {
	cfg := testStreamerConfig("snapshot")
	var calls atomic.Int32
	cfg.SnapshotFactory = func() Source {
		calls.Add(1)
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			return errors.New("snapshots unavailable")
		}}
	}
	cfg.RTSPFactory = func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
		t.Error("RTSP must not be used in snapshot mode")
		return nil, errors.New("no")
	}
	s := NewStreamer(cfg)
	defer s.Close()

	_, release := s.Subscribe()
	defer release()
	eventually(t, 2*time.Second, "offline with error and retry", func() bool {
		st := s.Status()
		return calls.Load() >= 2 && (st.Mode == "offline" || st.Mode == "starting") && (st.Error != "" || st.Mode == "starting")
	})
	// At least once the status must have been offline with the error text.
	sawOffline := false
	eventually(t, 2*time.Second, "offline status", func() bool {
		st := s.Status()
		if st.Mode == "offline" && st.Error == "snapshots unavailable" {
			sawOffline = true
		}
		return sawOffline
	})
}

func TestStreamerIdleStopClearsHubAndRestartWorks(t *testing.T) {
	cfg := testStreamerConfig("snapshot")
	var mu sync.Mutex
	var starts, cancels int
	cfg.SnapshotFactory = func() Source {
		mu.Lock()
		starts++
		mu.Unlock()
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			publish([]byte("frame"))
			<-ctx.Done()
			mu.Lock()
			cancels++
			mu.Unlock()
			return ctx.Err()
		}}
	}
	s := NewStreamer(cfg)
	defer s.Close()

	ch, release := s.Subscribe()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("no frame")
	}
	release()

	eventually(t, time.Second, "idle after timeout", func() bool {
		st := s.Status()
		return st.Mode == "idle" && st.Viewers == 0 && st.LastFrameAgeMS == nil && st.FPS == 0
	})
	if last, _ := s.Hub().Last(); last != nil {
		t.Fatalf("hub still has a stale frame: %x", last)
	}
	mu.Lock()
	gotStarts, gotCancels := starts, cancels
	mu.Unlock()
	if gotStarts != 1 || gotCancels != 1 {
		t.Fatalf("starts=%d cancels=%d, want 1/1", gotStarts, gotCancels)
	}

	// A new viewer starts a fresh pipeline and hub has no stale frame.
	ch2, release2 := s.Subscribe()
	defer release2()
	if last, _ := s.Hub().Last(); last != nil {
		t.Fatalf("hub not empty at new start: %x", last)
	}
	select {
	case <-ch2:
	case <-time.After(time.Second):
		t.Fatal("no frame after restart")
	}
	mu.Lock()
	gotStarts = starts
	mu.Unlock()
	if gotStarts != 2 {
		t.Fatalf("starts = %d, want 2", gotStarts)
	}
}

func TestStreamerReconnectCancelsIdleStop(t *testing.T) {
	cfg := testStreamerConfig("snapshot")
	cfg.IdleTimeout = 80 * time.Millisecond
	var mu sync.Mutex
	var starts, cancels int
	cfg.SnapshotFactory = func() Source {
		mu.Lock()
		starts++
		mu.Unlock()
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				publish(validJPEG())
				select {
				case <-ctx.Done():
					mu.Lock()
					cancels++
					mu.Unlock()
					return ctx.Err()
				case <-ticker.C:
				}
			}
		}}
	}
	s := NewStreamer(cfg)
	defer s.Close()

	ch, release := s.Subscribe()
	<-ch
	release()
	time.Sleep(30 * time.Millisecond)
	ch2, release2 := s.Subscribe()
	defer release2()
	<-ch2
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	gotStarts, gotCancels := starts, cancels
	mu.Unlock()
	if gotStarts != 1 || gotCancels != 0 {
		t.Fatalf("pipeline was restarted or stopped: starts=%d cancels=%d", gotStarts, gotCancels)
	}
	if st := s.Status(); st.Viewers != 1 || st.Mode != "snapshot" {
		t.Fatalf("status = %+v", st)
	}
}

func TestStreamerFPSAndLastFrameAge(t *testing.T) {
	cfg := testStreamerConfig("snapshot")
	cfg.SnapshotFactory = func() Source {
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			for i := 0; i < 20; i++ {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				publish(validJPEG())
				time.Sleep(10 * time.Millisecond)
			}
			<-ctx.Done()
			return ctx.Err()
		}}
	}
	s := NewStreamer(cfg)
	defer s.Close()

	_, release := s.Subscribe()
	defer release()
	eventually(t, time.Second, "fps", func() bool {
		st := s.Status()
		return st.Mode == "snapshot" && st.FPS > 5 && st.FPS < 200
	})
	st := s.Status()
	if st.LastFrameAgeMS == nil || *st.LastFrameAgeMS > 500 {
		t.Fatalf("last_frame_age_ms = %v", st.LastFrameAgeMS)
	}
}

func TestStreamerCloseStopsPipeline(t *testing.T) {
	cfg := testStreamerConfig("snapshot")
	canceled := make(chan struct{})
	cfg.SnapshotFactory = func() Source {
		return &fakeSource{name: "snapshot", run: func(ctx context.Context, publish func([]byte)) error {
			publish(validJPEG())
			<-ctx.Done()
			close(canceled)
			return ctx.Err()
		}}
	}
	s := NewStreamer(cfg)
	ch, _ := s.Subscribe()
	<-ch
	s.Close()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("source was not canceled by Close")
	}
	// Subscribe after Close must not start a pipeline or panic.
	ch2, release := s.Subscribe()
	select {
	case _, ok := <-ch2:
		if ok {
			t.Fatal("unexpected frame after Close")
		}
	default:
	}
	release()
}
