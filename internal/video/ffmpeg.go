package video

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"webcam/internal/redact"
)

// FFmpegOptions configures the RTSP→MJPEG ffmpeg source.
type FFmpegOptions struct {
	URL               string
	FPS               int
	Width             int
	Quality           int
	FirstFrameTimeout time.Duration
	StallTimeout      time.Duration
	Bin               string
	// Command overrides process creation (used by tests).
	Command func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// FFmpegSource runs ffmpeg on an RTSP stream and publishes JPEG frames.
type FFmpegSource struct {
	opts    FFmpegOptions
	command func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// NewFFmpegSource applies defaults and returns an ffmpeg source.
func NewFFmpegSource(opts FFmpegOptions) *FFmpegSource {
	if opts.FPS <= 0 {
		opts.FPS = 10
	}
	if opts.Width <= 0 {
		opts.Width = 960
	}
	if opts.Quality <= 0 {
		opts.Quality = 10
	}
	if opts.FirstFrameTimeout <= 0 {
		opts.FirstFrameTimeout = 8 * time.Second
	}
	if opts.StallTimeout <= 0 {
		opts.StallTimeout = 10 * time.Second
	}
	if opts.Bin == "" {
		opts.Bin = "ffmpeg"
	}
	command := opts.Command
	if command == nil {
		command = exec.CommandContext
	}
	return &FFmpegSource{opts: opts, command: command}
}

// Name implements Source.
func (s *FFmpegSource) Name() string { return "rtsp" }

// Args returns the ffmpeg argument list (without the binary name).
func (s *FFmpegSource) Args() []string {
	return []string{
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-rtsp_transport", "tcp",
		"-timeout", "5000000",
		"-i", s.opts.URL,
		"-an", "-sn", "-dn",
		"-vf", fmt.Sprintf("fps=%d,scale=%d:-2", s.opts.FPS, s.opts.Width),
		"-c:v", "mjpeg",
		"-q:v", strconv.Itoa(s.opts.Quality),
		"-f", "mjpeg",
		"pipe:1",
	}
}

func (s *FFmpegSource) clean(text string) string {
	return redact.URL(text)
}

// Run starts ffmpeg and publishes JPEG frames until the stream fails, stalls
// or ctx is canceled.
func (s *FFmpegSource) Run(ctx context.Context, publish func([]byte)) error {
	if strings.TrimSpace(s.opts.URL) == "" {
		return errors.New("RTSP URL не задан")
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := s.command(runCtx, s.opts.Bin, s.Args()...)
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = 2 * time.Second
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("ffmpeg stdout: %w", err)
	}
	stderr := &tailBuffer{max: 8192}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("запуск ffmpeg: %s", s.clean(err.Error()))
	}

	frameSig := make(chan struct{}, 1)
	timeoutCh := make(chan error, 1)
	watchDone := make(chan struct{})

	go func() {
		defer close(watchDone)
		seenFrame := false
		timer := time.NewTimer(s.opts.FirstFrameTimeout)
		defer timer.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-frameSig:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(s.opts.StallTimeout)
				seenFrame = true
			case <-timer.C:
				if seenFrame {
					timeoutCh <- fmt.Errorf("ffmpeg не получал кадры %s", s.opts.StallTimeout)
				} else {
					timeoutCh <- fmt.Errorf("ffmpeg не получил кадр за %s", s.opts.FirstFrameTimeout)
				}
				cancel()
				return
			}
		}
	}()

	frames := 0
	splitErr := splitJPEG(stdout, 16<<20, func(jpeg []byte) error {
		select {
		case frameSig <- struct{}{}:
		default:
		}
		frames++
		publish(jpeg)
		return nil
	})

	cancel()
	waitErr := cmd.Wait()
	<-watchDone

	select {
	case terr := <-timeoutCh:
		return terr
	default:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if splitErr != nil {
		return fmt.Errorf("чтение потока ffmpeg: %s", s.clean(splitErr.Error()))
	}
	detail := strings.TrimSpace(s.clean(stderr.String()))
	if waitErr != nil {
		if detail != "" {
			return fmt.Errorf("ffmpeg завершился с ошибкой: %s", detail)
		}
		return fmt.Errorf("ffmpeg завершился с ошибкой: %s", s.clean(waitErr.Error()))
	}
	if frames == 0 {
		if detail != "" {
			return fmt.Errorf("ffmpeg завершился без кадров: %s", detail)
		}
		return errors.New("ffmpeg завершился без кадров")
	}
	return errors.New("ffmpeg завершил поток")
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		copy(b.buf, b.buf[len(b.buf)-b.max:])
		b.buf = b.buf[:b.max]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

var _ io.Writer = (*tailBuffer)(nil)
