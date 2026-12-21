package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxSnapshotBytes = 8 << 20

// SnapshotOptions configures SnapshotSource.
type SnapshotOptions struct {
	BaseURL      string
	User         string
	Pass         string
	FPS          int
	Client       *http.Client
	StallTimeout time.Duration
	Now          func() time.Time
}

// SnapshotSource polls /webcapture.jpg and turns snapshots into a frame stream.
type SnapshotSource struct {
	baseURL string
	user    string
	pass    string
	fps     int
	client  *http.Client
	stall   time.Duration
	now     func() time.Time
}

// NewSnapshotSource applies defaults and returns a snapshot source.
func NewSnapshotSource(opts SnapshotOptions) *SnapshotSource {
	fps := opts.FPS
	if fps < 1 {
		fps = 6
	}
	if fps > 30 {
		fps = 30
	}
	stall := opts.StallTimeout
	if stall <= 0 {
		stall = 10 * time.Second
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &SnapshotSource{
		baseURL: strings.TrimRight(opts.BaseURL, "/"),
		user:    opts.User,
		pass:    opts.Pass,
		fps:     fps,
		client:  client,
		stall:   stall,
		now:     now,
	}
}

// Name implements Source.
func (s *SnapshotSource) Name() string { return "snapshot" }

// Run polls the camera until ctx is canceled, the camera stays unavailable
// for longer than StallTimeout, or publish returns normally.
func (s *SnapshotSource) Run(ctx context.Context, publish func([]byte)) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	lastOK := s.now()
	var lastErr error

	markOK := func() {
		mu.Lock()
		lastOK = s.now()
		lastErr = nil
		mu.Unlock()
	}
	setErr := func(err error) {
		mu.Lock()
		lastErr = err
		mu.Unlock()
	}
	state := func() (time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		return lastOK, lastErr
	}

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-runCtx.Done():
					return
				case _, ok := <-jobs:
					if !ok {
						return
					}
				}
				jpeg, err := s.fetch(runCtx)
				if err != nil {
					if runCtx.Err() != nil {
						return
					}
					setErr(err)
					continue
				}
				markOK()
				publish(jpeg)
			}
		}()
	}

	finish := func(err error) error {
		cancel()
		close(jobs)
		wg.Wait()
		return err
	}

	ticker := time.NewTicker(time.Second / time.Duration(s.fps))
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return finish(ctx.Err())
		case <-ticker.C:
			okAt, err := state()
			if s.now().Sub(okAt) > s.stall {
				if err == nil {
					err = errors.New("нет успешных снимков")
				}
				return finish(fmt.Errorf("снимки недоступны дольше %s: %w", s.stall, err))
			}
			select {
			case jobs <- struct{}{}:
			default:
			}
		}
	}
}

func (s *SnapshotSource) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/webcapture.jpg?command=snap&channel=0", nil)
	if err != nil {
		return nil, fmt.Errorf("запрос снимка: %w", err)
	}
	req.SetBasicAuth(s.user, s.pass)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("запрос снимка: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil || !strings.EqualFold(mediaType, "image/jpeg") {
		return nil, fmt.Errorf("неожиданный Content-Type %q", ct)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSnapshotBytes+1))
	if err != nil {
		return nil, fmt.Errorf("чтение снимка: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("пустой снимок")
	}
	if len(data) > maxSnapshotBytes {
		return nil, fmt.Errorf("снимок больше %d байт", maxSnapshotBytes)
	}
	soi := bytes.Index(data, []byte{0xFF, 0xD8})
	if soi < 0 {
		return nil, errors.New("ответ не является JPEG")
	}
	eoi := bytes.LastIndex(data, []byte{0xFF, 0xD9})
	if eoi < soi+2 {
		return nil, errors.New("ответ не является JPEG")
	}
	return data[soi : eoi+2], nil
}
