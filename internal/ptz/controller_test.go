package ptz

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"webcam/internal/onvif"
)

type moveCall struct{ x, y, zoom float64 }

type fakeDriver struct {
	mu          sync.Mutex
	moves       []moveCall
	stops       int
	homes       int
	statusCalls int
	status      onvif.PTZStatus
	statusErr   error
	moveErr     error
	stopErr     error
	homeErr     error
}

func (f *fakeDriver) Move(ctx context.Context, x, y, zoom float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, moveCall{x, y, zoom})
	return f.moveErr
}

func (f *fakeDriver) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	return f.stopErr
}

func (f *fakeDriver) Home(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.homes++
	return f.homeErr
}

func (f *fakeDriver) Status(ctx context.Context) (onvif.PTZStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusCalls++
	return f.status, f.statusErr
}

func (f *fakeDriver) setStatus(st onvif.PTZStatus, err error) {
	f.mu.Lock()
	f.status, f.statusErr = st, err
	f.mu.Unlock()
}

func (f *fakeDriver) setErrors(moveErr, stopErr, homeErr error) {
	f.mu.Lock()
	f.moveErr, f.stopErr, f.homeErr = moveErr, stopErr, homeErr
	f.mu.Unlock()
}

func (f *fakeDriver) counts() (moves, stops, homes, statusCalls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.moves), f.stops, f.homes, f.statusCalls
}

func (f *fakeDriver) lastMove() moveCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.moves) == 0 {
		return moveCall{}
	}
	return f.moves[len(f.moves)-1]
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

func TestMoveValidation(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, 5*time.Second, nil)
	defer c.Stop(context.Background())

	invalid := []moveCall{
		{math.NaN(), 0, 0},
		{0, math.Inf(1), 0},
		{0, 0, math.Inf(-1)},
		{0, 0, 0},
		{1.01, 0, 0},
		{0, -1.01, 0},
		{0, 0, 1.01},
		{0, 0, -1.01},
	}
	for _, v := range invalid {
		err := c.Move(context.Background(), v.x, v.y, v.zoom)
		if err == nil || !errors.Is(err, ErrInvalidVector) {
			t.Errorf("Move(%v,%v,%v) err = %v, want ErrInvalidVector", v.x, v.y, v.zoom, err)
		}
	}
	if moves, _, _, _ := drv.counts(); moves != 0 {
		t.Fatalf("driver received %d invalid moves", moves)
	}

	valid := []moveCall{{0.6, 0, 0}, {-1, -1, -1}, {0, 0, 1}, {0, 0, -1}}
	for _, v := range valid {
		if err := c.Move(context.Background(), v.x, v.y, v.zoom); err != nil {
			t.Fatalf("Move(%v,%v,%v): %v", v.x, v.y, v.zoom, err)
		}
		got := drv.lastMove()
		if got.x != v.x || got.y != v.y || got.zoom != v.zoom {
			t.Fatalf("driver got %+v, want %+v", got, v)
		}
	}
}

func TestWatchdogStopsAfterMove(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, 120*time.Millisecond, nil)
	start := time.Now()
	if err := c.Move(context.Background(), 0.6, 0, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, time.Second, "watchdog stop", func() bool {
		_, stops, _, _ := drv.counts()
		return stops == 1
	})
	if elapsed := time.Since(start); elapsed < 100*time.Millisecond {
		t.Fatalf("watchdog fired too early: %v", elapsed)
	}
	time.Sleep(200 * time.Millisecond)
	if _, stops, _, _ := drv.counts(); stops != 1 {
		t.Fatalf("stops = %d, want exactly 1", stops)
	}
	if v := c.View(context.Background()); v.Error != "" {
		t.Fatalf("view error = %q", v.Error)
	}
}

func TestRepeatedMoveExtendsWatchdog(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, 300*time.Millisecond, nil)
	if err := c.Move(context.Background(), 0.3, 0, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	if err := c.Move(context.Background(), 0.3, 0, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(110 * time.Millisecond)
	if _, stops, _, _ := drv.counts(); stops != 0 {
		t.Fatalf("watchdog fired despite keepalive: stops=%d", stops)
	}
	eventually(t, time.Second, "watchdog stop after keepalive ends", func() bool {
		_, stops, _, _ := drv.counts()
		return stops == 1
	})
	time.Sleep(150 * time.Millisecond)
	if _, stops, _, _ := drv.counts(); stops != 1 {
		t.Fatalf("stops = %d, want 1", stops)
	}
}

func TestExplicitStopDisarmsWatchdog(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, 100*time.Millisecond, nil)
	if err := c.Move(context.Background(), 0, 0.5, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, stops, _, _ := drv.counts(); stops != 1 {
		t.Fatalf("stops = %d, want exactly the manual stop", stops)
	}
}

func TestHomeDisarmsWatchdog(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, 100*time.Millisecond, nil)
	if err := c.Move(context.Background(), 0, 0, 0.5); err != nil {
		t.Fatal(err)
	}
	if err := c.Home(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, stops, homes, _ := drv.counts(); stops != 0 || homes != 1 {
		t.Fatalf("stops=%d homes=%d, want 0/1", stops, homes)
	}
}

func TestWatchdogStopErrorIsReported(t *testing.T) {
	drv := &fakeDriver{}
	drv.setErrors(nil, errors.New("stop failed"), nil)
	c := NewController(drv, 80*time.Millisecond, nil)
	if err := c.Move(context.Background(), 0.5, 0, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, time.Second, "watchdog stop attempt", func() bool {
		_, stops, _, _ := drv.counts()
		return stops == 1
	})
	if v := c.View(context.Background()); !strings.Contains(v.Error, "stop failed") {
		t.Fatalf("view error = %q, want stop failed", v.Error)
	}
}

func TestViewTelemetryLatchesAndCacheWorks(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, time.Second, nil)
	c.statusCache = 25 * time.Millisecond

	v := c.View(context.Background())
	if v.Telemetry || v.Pan != 0 || v.Tilt != 0 || v.Zoom != 0 || v.Moving || v.Error != "" {
		t.Fatalf("initial view = %+v", v)
	}
	c.View(context.Background())
	if _, _, _, calls := drv.counts(); calls != 1 {
		t.Fatalf("status calls = %d, want 1 (cache)", calls)
	}

	time.Sleep(35 * time.Millisecond)
	drv.setStatus(onvif.PTZStatus{Pan: 0.25, Tilt: -0.5, Zoom: 0.75, Moving: true}, nil)
	v = c.View(context.Background())
	if !v.Telemetry || !v.Moving || v.Pan != 0.25 || v.Tilt != -0.5 || v.Zoom != 0.75 {
		t.Fatalf("moving view = %+v", v)
	}

	time.Sleep(35 * time.Millisecond)
	drv.setStatus(onvif.PTZStatus{}, nil)
	v = c.View(context.Background())
	if !v.Telemetry {
		t.Fatal("telemetry flag must stay latched at true")
	}
	if v.Pan != 0 || v.Tilt != 0 || v.Zoom != 0 || v.Moving {
		t.Fatalf("latest values should be reported: %+v", v)
	}
}

func TestViewStatusErrorKeepsLastValuesAndClearsOnRecovery(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, time.Second, nil)
	c.statusCache = 20 * time.Millisecond

	drv.setStatus(onvif.PTZStatus{Pan: 0.5}, nil)
	if v := c.View(context.Background()); v.Pan != 0.5 || !v.Telemetry || v.Error != "" {
		t.Fatalf("view = %+v", v)
	}
	time.Sleep(30 * time.Millisecond)
	drv.setStatus(onvif.PTZStatus{Pan: 0.9}, errors.New("status timeout"))
	v := c.View(context.Background())
	if !strings.Contains(v.Error, "status timeout") {
		t.Fatalf("error = %q", v.Error)
	}
	if v.Pan != 0.5 {
		t.Fatalf("pan = %v, want last known 0.5", v.Pan)
	}
	time.Sleep(30 * time.Millisecond)
	drv.setStatus(onvif.PTZStatus{Pan: 0.5}, nil)
	if v := c.View(context.Background()); v.Error != "" {
		t.Fatalf("error not cleared after recovery: %q", v.Error)
	}
}

func TestCommandErrorPersistsUntilSuccessfulCommand(t *testing.T) {
	drv := &fakeDriver{}
	c := NewController(drv, 5*time.Second, nil)
	defer c.Stop(context.Background())
	drv.setErrors(errors.New("camera busy"), nil, nil)

	if err := c.Move(context.Background(), 0.5, 0, 0); err == nil {
		t.Fatal("expected move error")
	}
	// A successful status poll must not hide the failed command.
	if v := c.View(context.Background()); !strings.Contains(v.Error, "camera busy") {
		t.Fatalf("view error = %q, want camera busy", v.Error)
	}
	drv.setErrors(nil, nil, nil)
	if err := c.Move(context.Background(), 0.5, 0, 0); err != nil {
		t.Fatalf("second move: %v", err)
	}
	if v := c.View(context.Background()); v.Error != "" {
		t.Fatalf("error not cleared after successful move: %q", v.Error)
	}
}
