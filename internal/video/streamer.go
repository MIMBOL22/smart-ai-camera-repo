package video

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

// StreamerConfig configures the hybrid video pipeline.
type StreamerConfig struct {
	Mode              string
	FallbackAfter     time.Duration
	IdleTimeout       time.Duration
	RestartDelay      time.Duration
	FirstFrameTimeout time.Duration
	StallTimeout      time.Duration
	RTSPFactory       func(ctx context.Context, firstFrameTimeout time.Duration) (Source, error)
	SnapshotFactory   func() Source
	Logf              func(format string, args ...any)
	Now               func() time.Time
}

// Status is the JSON-serializable video pipeline state.
type Status struct {
	ConfiguredMode string  `json:"configured_mode"`
	Mode           string  `json:"mode"`
	FPS            float64 `json:"fps"`
	Viewers        int     `json:"viewers"`
	LastFrameAgeMS *int64  `json:"last_frame_age_ms"`
	Error          string  `json:"error"`
}

// Streamer owns the frame source lifecycle: it starts on the first viewer,
// publishes frames into Hub and stops after the last viewer plus IdleTimeout.
type Streamer struct {
	cfg StreamerConfig
	hub *Hub
	now func() time.Time

	mu         sync.Mutex
	viewers    int
	running    bool
	closed     bool
	gen        uint64
	cancel     context.CancelFunc
	idleTimer  *time.Timer
	mode       string
	errMsg     string
	lastFrame  time.Time
	frameTimes []time.Time
}

// NewStreamer applies defaults and creates a Streamer.
func NewStreamer(cfg StreamerConfig) *Streamer {
	if cfg.Mode == "" {
		cfg.Mode = "auto"
	}
	if cfg.FallbackAfter <= 0 {
		cfg.FallbackAfter = 8 * time.Second
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 10 * time.Second
	}
	if cfg.RestartDelay <= 0 {
		cfg.RestartDelay = 2 * time.Second
	}
	if cfg.FirstFrameTimeout <= 0 {
		cfg.FirstFrameTimeout = 10 * time.Second
	}
	if cfg.StallTimeout <= 0 {
		cfg.StallTimeout = 10 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	return &Streamer{
		cfg:  cfg,
		hub:  NewHub(),
		now:  cfg.Now,
		mode: "idle",
	}
}

// Hub returns the shared frame hub.
func (s *Streamer) Hub() *Hub { return s.hub }

// Subscribe registers a viewer and starts the pipeline if it is not running.
func (s *Streamer) Subscribe() (<-chan []byte, func()) {
	ch, hubCancel := s.hub.Subscribe()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		hubCancel()
		closedCh := make(chan []byte)
		close(closedCh)
		return closedCh, func() {}
	}
	s.viewers++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	if !s.running {
		s.startLocked()
	}
	s.mu.Unlock()

	var once sync.Once
	release := func() {
		once.Do(func() {
			hubCancel()
			s.releaseViewer()
		})
	}
	return ch, release
}

// startLocked must be called with s.mu held.
func (s *Streamer) startLocked() {
	s.gen++
	gen := s.gen
	s.running = true
	s.mode = "starting"
	s.errMsg = ""
	s.lastFrame = time.Time{}
	s.frameTimes = nil
	s.hub.Clear()

	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	go s.run(ctx, gen)
}

func (s *Streamer) releaseViewer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.viewers > 0 {
		s.viewers--
	}
	if s.viewers == 0 && s.running && !s.closed {
		gen := s.gen
		if s.idleTimer != nil {
			s.idleTimer.Stop()
		}
		s.idleTimer = time.AfterFunc(s.cfg.IdleTimeout, func() {
			s.stopIfIdle(gen)
		})
	}
}

func (s *Streamer) stopIfIdle(gen uint64) {
	s.mu.Lock()
	if s.closed || !s.running || s.gen != gen || s.viewers > 0 {
		s.mu.Unlock()
		return
	}
	s.gen++
	s.running = false
	s.mode = "idle"
	s.errMsg = ""
	s.lastFrame = time.Time{}
	s.frameTimes = nil
	s.idleTimer = nil
	cancel := s.cancel
	s.cancel = nil
	s.hub.Clear()
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Close stops the pipeline and prevents new subscriptions from starting it.
func (s *Streamer) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.gen++
	s.running = false
	s.mode = "idle"
	s.errMsg = ""
	s.lastFrame = time.Time{}
	s.frameTimes = nil
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	cancel := s.cancel
	s.cancel = nil
	s.hub.Clear()
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Status returns a consistent snapshot of the video pipeline state.
func (s *Streamer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{
		ConfiguredMode: s.cfg.Mode,
		Mode:           s.mode,
		Viewers:        s.viewers,
		Error:          s.errMsg,
	}
	if s.lastFrame.IsZero() {
		return st
	}
	now := s.now()
	age := now.Sub(s.lastFrame)
	if age < 0 {
		age = 0
	}
	ms := age.Milliseconds()
	st.LastFrameAgeMS = &ms
	if age <= 2*time.Second {
		st.FPS = s.fpsLocked(now)
	}
	return st
}

// fpsLocked must be called with s.mu held.
func (s *Streamer) fpsLocked(now time.Time) float64 {
	if len(s.frameTimes) < 2 {
		return 0
	}
	first, last := s.frameTimes[0], s.frameTimes[len(s.frameTimes)-1]
	span := last.Sub(first).Seconds()
	if span <= 0 || now.Sub(last) > 2*time.Second {
		return 0
	}
	fps := float64(len(s.frameTimes)-1) / span
	return math.Round(fps*10) / 10
}

func (s *Streamer) publishFrame(gen uint64, sourceMode string, jpeg []byte) {
	if len(jpeg) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen || !s.running {
		return
	}
	now := s.now()
	s.lastFrame = now
	s.frameTimes = append(s.frameTimes, now)
	cutoff := now.Add(-2 * time.Second)
	drop := 0
	for drop < len(s.frameTimes) && s.frameTimes[drop].Before(cutoff) {
		drop++
	}
	if drop > 0 {
		s.frameTimes = append(s.frameTimes[:0], s.frameTimes[drop:]...)
	}
	s.mode = sourceMode
	s.errMsg = ""
	s.hub.Publish(jpeg)
}

func (s *Streamer) setState(gen uint64, mode, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen || !s.running {
		return
	}
	s.mode = mode
	s.errMsg = errMsg
}

func (s *Streamer) run(ctx context.Context, gen uint64) {
	switch s.cfg.Mode {
	case "snapshot":
		s.runSnapshotLoop(ctx, gen)
	case "rtsp":
		s.runRTSPLoop(ctx, gen)
	default:
		s.runAuto(ctx, gen)
	}
}

func (s *Streamer) runSource(ctx context.Context, gen uint64, src Source, sourceMode string) error {
	if src == nil {
		return errors.New("источник кадров не настроен")
	}
	err := src.Run(ctx, func(jpeg []byte) {
		s.publishFrame(gen, sourceMode, jpeg)
	})
	if err == nil && ctx.Err() == nil {
		err = errors.New("источник кадров завершился")
	}
	return err
}

func (s *Streamer) rtspSource(ctx context.Context, firstFrameTimeout time.Duration) (Source, error) {
	if s.cfg.RTSPFactory == nil {
		return nil, errors.New("RTSP-источник не настроен")
	}
	return s.cfg.RTSPFactory(ctx, firstFrameTimeout)
}

func (s *Streamer) snapshotSource() Source {
	if s.cfg.SnapshotFactory == nil {
		return nil
	}
	return s.cfg.SnapshotFactory()
}

func (s *Streamer) runAuto(ctx context.Context, gen uint64) {
	s.setState(gen, "starting", "")
	src, err := s.rtspSource(ctx, s.cfg.FallbackAfter)
	if err == nil {
		err = s.runSource(ctx, gen, src, "rtsp")
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.cfg.Logf("RTSP недоступен, переключаюсь на снимки: %v", err)
	}
	for {
		if ctx.Err() != nil {
			return
		}
		s.setState(gen, "starting", "")
		err := s.runSource(ctx, gen, s.snapshotSource(), "snapshot")
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("snapshot-источник завершился")
		}
		s.setState(gen, "offline", err.Error())
		s.cfg.Logf("снимки недоступны: %v", err)
		if !sleepCtx(ctx, s.cfg.RestartDelay) {
			return
		}
	}
}

func (s *Streamer) runRTSPLoop(ctx context.Context, gen uint64) {
	for {
		if ctx.Err() != nil {
			return
		}
		s.setState(gen, "starting", "")
		var err error
		src, factoryErr := s.rtspSource(ctx, s.cfg.FirstFrameTimeout)
		if factoryErr != nil {
			err = factoryErr
		} else {
			err = s.runSource(ctx, gen, src, "rtsp")
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("RTSP-источник завершился")
		}
		s.setState(gen, "offline", err.Error())
		s.cfg.Logf("RTSP: %v", err)
		if !sleepCtx(ctx, s.cfg.RestartDelay) {
			return
		}
	}
}

func (s *Streamer) runSnapshotLoop(ctx context.Context, gen uint64) {
	for {
		if ctx.Err() != nil {
			return
		}
		s.setState(gen, "starting", "")
		err := s.runSource(ctx, gen, s.snapshotSource(), "snapshot")
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("snapshot-источник завершился")
		}
		s.setState(gen, "offline", err.Error())
		s.cfg.Logf("снимки недоступны: %v", err)
		if !sleepCtx(ctx, s.cfg.RestartDelay) {
			return
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
