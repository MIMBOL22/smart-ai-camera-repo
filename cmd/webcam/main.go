package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"webcam/internal/config"
	"webcam/internal/onvif"
	"webcam/internal/ptz"
	"webcam/internal/server"
	"webcam/internal/video"
	"webcam/internal/webui"
)

type cameraPTZDriver struct {
	client *onvif.Client
	token  string
}

func (d *cameraPTZDriver) Move(ctx context.Context, x, y, zoom float64) error {
	return d.client.ContinuousMove(ctx, d.token, x, y, zoom)
}

func (d *cameraPTZDriver) Stop(ctx context.Context) error {
	return d.client.Stop(ctx, d.token)
}

func (d *cameraPTZDriver) Home(ctx context.Context) error {
	return d.client.GotoHomePosition(ctx, d.token)
}

func (d *cameraPTZDriver) Status(ctx context.Context) (onvif.PTZStatus, error) {
	return d.client.GetStatus(ctx, d.token)
}

func main() {
	logger := log.New(os.Stderr, "webcam: ", log.LstdFlags)
	if err := run(logger); err != nil {
		logger.Printf("ошибка: %v", err)
		os.Exit(1)
	}
}

func run(logger *log.Logger) error {
	cfg, err := config.Load(".")
	if err != nil {
		return err
	}
	logf := func(format string, args ...any) { logger.Printf(format, args...) }

	client := onvif.NewClient(cfg.CameraHost, cfg.CameraOnvifPort, cfg.CameraUser, cfg.CameraPassword)

	var camInfo onvif.DeviceInfo
	infoCtx, cancelInfo := context.WithTimeout(context.Background(), 6*time.Second)
	if info, err := client.GetDeviceInformation(infoCtx); err != nil {
		logf("камера пока не отвечает на ONVIF: %v", err)
	} else {
		camInfo = info
		logf("камера: %s %s (прошивка %s)", info.Manufacturer, info.Model, info.FirmwareVersion)
	}
	cancelInfo()

	profileToken := "000"
	profilesCtx, cancelProfiles := context.WithTimeout(context.Background(), 6*time.Second)
	if profiles, err := client.GetProfiles(profilesCtx); err != nil {
		logf("не удалось получить профили ONVIF: %v (использую профиль %s)", err, profileToken)
	} else if len(profiles) > 0 {
		profileToken = profiles[0].Token
	}
	cancelProfiles()

	rtspFactory := func(ctx context.Context, firstFrameTimeout time.Duration) (video.Source, error) {
		raw := cfg.CameraRTSPURL
		if raw == "" {
			uriCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			uri, err := client.GetStreamURI(uriCtx, profileToken)
			cancel()
			if err != nil {
				logf("GetStreamUri: %v; использую RTSP URL по умолчанию", err)
			} else {
				raw = uri
			}
		}
		authorized, err := onvif.AuthorizeRTSPURL(raw, cfg.CameraHost, cfg.CameraRTSPPort, cfg.CameraUser, cfg.CameraPassword)
		if err != nil {
			return nil, err
		}
		return video.NewFFmpegSource(video.FFmpegOptions{
			URL:               authorized,
			FPS:               cfg.StreamFPS,
			Width:             cfg.StreamWidth,
			Quality:           cfg.StreamJPEGQuality,
			FirstFrameTimeout: firstFrameTimeout,
			StallTimeout:      10 * time.Second,
		}), nil
	}

	snapshotBaseURL := "http://" + net.JoinHostPort(cfg.CameraHost, "80")
	snapshotFactory := func() video.Source {
		return video.NewSnapshotSource(video.SnapshotOptions{
			BaseURL:      snapshotBaseURL,
			User:         cfg.CameraUser,
			Pass:         cfg.CameraPassword,
			FPS:          cfg.SnapshotFPS,
			StallTimeout: 10 * time.Second,
		})
	}

	streamer := video.NewStreamer(video.StreamerConfig{
		Mode:              cfg.VideoMode,
		FallbackAfter:     cfg.RTSPFallbackAfter,
		IdleTimeout:       cfg.StreamIdleTimeout,
		RestartDelay:      2 * time.Second,
		FirstFrameTimeout: 10 * time.Second,
		StallTimeout:      10 * time.Second,
		RTSPFactory:       rtspFactory,
		SnapshotFactory:   snapshotFactory,
		Logf:              logf,
	})
	defer streamer.Close()

	controller := ptz.NewController(&cameraPTZDriver{client: client, token: profileToken}, cfg.PTZMoveTTL, logf)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = controller.Stop(ctx)
	}()
	controller.View(context.Background())

	handler := server.New(server.Config{
		CameraHost: cfg.CameraHost,
		CameraInfo: camInfo,
		Streamer:   streamer,
		PTZ:        controller,
		Static:     webui.FS(),
		Logf:       logf,
	})
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logf("сервер запущен: %s (режим видео: %s)", displayURL(cfg.HTTPAddr), cfg.VideoMode)
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("HTTP-сервер: %w", err)
		}
		return nil
	case <-sigCtx.Done():
		logf("остановка…")
		streamer.Close()
		_ = srv.Close()
		return nil
	}
}

func displayURL(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "http://localhost" + addr
	}
	return "http://" + addr
}
