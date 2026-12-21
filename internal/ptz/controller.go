// Package ptz serializes PTZ commands, adds a watchdog auto-stop and keeps a
// cached view of the camera's (often unreliable) position telemetry.
package ptz

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"webcam/internal/onvif"
)

// ErrInvalidVector is returned when a move vector is outside [-1, 1], zero or
// contains NaN/Inf.
var ErrInvalidVector = errors.New("некорректный вектор PTZ")

// Driver is the camera-side PTZ implementation.
type Driver interface {
	Move(ctx context.Context, x, y, zoom float64) error
	Stop(ctx context.Context) error
	Home(ctx context.Context) error
	Status(ctx context.Context) (onvif.PTZStatus, error)
}

// View is the PTZ state exposed by GET /api/status.
type View struct {
	Pan       float64 `json:"pan"`
	Tilt      float64 `json:"tilt"`
	Zoom      float64 `json:"zoom"`
	Moving    bool    `json:"moving"`
	Telemetry bool    `json:"telemetry"`
	Error     string  `json:"error"`
}

// Controller guards PTZ access to one camera.
type Controller struct {
	driver Driver
	ttl    time.Duration
	logf   func(string, ...any)
	now    func() time.Time

	statusCache   time.Duration
	statusTimeout time.Duration
	stopTimeout   time.Duration

	// cmdMu serializes all network calls to the driver.
	cmdMu sync.Mutex

	mu            sync.Mutex
	gen           uint64
	timer         *time.Timer
	cmdErr        string
	statusErr     string
	telemetry     bool
	lastStatus    onvif.PTZStatus
	statusFetched bool
	statusAt      time.Time
}

// NewController creates a PTZ controller. moveTTL is the idle time after
// which the watchdog sends Stop.
func NewController(driver Driver, moveTTL time.Duration, logf func(string, ...any)) *Controller {
	if moveTTL <= 0 {
		moveTTL = 1500 * time.Millisecond
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Controller{
		driver:        driver,
		ttl:           moveTTL,
		logf:          logf,
		now:           time.Now,
		statusCache:   time.Second,
		statusTimeout: 2 * time.Second,
		stopTimeout:   5 * time.Second,
	}
}

func validateVector(x, y, zoom float64) error {
	for _, v := range []float64{x, y, zoom} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -1 || v > 1 {
			return fmt.Errorf("%w: значения x, y, zoom должны быть числами в диапазоне -1..1", ErrInvalidVector)
		}
	}
	if x == 0 && y == 0 && zoom == 0 {
		return fmt.Errorf("%w: нулевой вектор движения", ErrInvalidVector)
	}
	return nil
}

// Move starts continuous movement and arms the watchdog.
func (c *Controller) Move(ctx context.Context, x, y, zoom float64) error {
	if err := validateVector(x, y, zoom); err != nil {
		return err
	}
	c.cmdMu.Lock()
	err := c.driver.Move(ctx, x, y, zoom)
	if err != nil {
		c.cmdMu.Unlock()
		c.mu.Lock()
		c.cmdErr = err.Error()
		c.mu.Unlock()
		return err
	}

	c.mu.Lock()
	c.gen++
	gen := c.gen
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(c.ttl, func() { c.watchdog(gen) })
	c.cmdErr = ""
	c.mu.Unlock()
	c.cmdMu.Unlock()
	return nil
}

// disarm cancels a pending watchdog. Callers must hold c.cmdMu.
func (c *Controller) disarm() {
	c.mu.Lock()
	c.gen++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.mu.Unlock()
}

// Stop stops all PTZ motion and cancels the watchdog.
func (c *Controller) Stop(ctx context.Context) error {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	c.disarm()

	err := c.driver.Stop(ctx)
	c.mu.Lock()
	if err != nil {
		c.cmdErr = err.Error()
	} else {
		c.cmdErr = ""
	}
	c.mu.Unlock()
	return err
}

// Home moves the camera to its home position and cancels the watchdog.
func (c *Controller) Home(ctx context.Context) error {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	c.disarm()

	err := c.driver.Home(ctx)
	c.mu.Lock()
	if err != nil {
		c.cmdErr = err.Error()
	} else {
		c.cmdErr = ""
	}
	c.mu.Unlock()
	return err
}

func (c *Controller) watchdog(gen uint64) {
	c.mu.Lock()
	if c.gen != gen || c.timer == nil {
		c.mu.Unlock()
		return
	}
	// Mark the timer as consumed but keep gen so a re-check below can detect
	// a command that arrives while we wait for cmdMu.
	c.timer = nil
	c.mu.Unlock()

	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	c.mu.Lock()
	if c.gen != gen || c.timer != nil {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), c.stopTimeout)
	defer cancel()
	err := c.driver.Stop(ctx)

	c.mu.Lock()
	if err != nil {
		c.cmdErr = err.Error()
		c.logf("PTZ watchdog: не удалось остановить камеру: %v", err)
	} else {
		c.cmdErr = ""
	}
	c.mu.Unlock()
}

// View refreshes the cached camera status (at most once per second) and
// returns the current PTZ view. It never fails: errors are reported in View.Error.
func (c *Controller) View(ctx context.Context) View {
	c.refreshStatus(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	errMsg := c.cmdErr
	if errMsg == "" {
		errMsg = c.statusErr
	}
	return View{
		Pan:       c.lastStatus.Pan,
		Tilt:      c.lastStatus.Tilt,
		Zoom:      c.lastStatus.Zoom,
		Moving:    c.lastStatus.Moving,
		Telemetry: c.telemetry,
		Error:     errMsg,
	}
}

func (c *Controller) refreshStatus(ctx context.Context) {
	now := c.now()
	c.mu.Lock()
	if c.statusFetched && now.Sub(c.statusAt) < c.statusCache {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	c.mu.Lock()
	if c.statusFetched && c.now().Sub(c.statusAt) < c.statusCache {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.statusTimeout)
	defer cancel()
	st, err := c.driver.Status(sctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.statusFetched = true
	c.statusAt = c.now()
	if err != nil {
		c.statusErr = err.Error()
		return
	}
	c.statusErr = ""
	c.lastStatus = st
	if st.Pan != 0 || st.Tilt != 0 || st.Zoom != 0 || st.Moving {
		c.telemetry = true
	}
}
