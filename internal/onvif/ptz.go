package onvif

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

// PTZStatus is the PTZ position and move state reported by the camera.
type PTZStatus struct {
	Pan          float64
	Tilt         float64
	Zoom         float64
	Moving       bool
	PanTiltState string
	ZoomState    string
}

// GetStatus reads the current PTZ status. Some cameras (including the target
// XM530) accept this call but keep returning zero position and IDLE.
func (c *Client) GetStatus(ctx context.Context, token string) (PTZStatus, error) {
	endpoint := c.endpoint(ctx, nsPTZ, "/onvif/ptz_service")
	body := `<tptz:GetStatus><tptz:ProfileToken>` + xmlEscape(token) + `</tptz:ProfileToken></tptz:GetStatus>`
	data, err := c.doRaw(ctx, endpoint, nsPTZ+"/GetStatus", body)
	if err != nil {
		return PTZStatus{}, fmt.Errorf("ONVIF GetStatus: %w", err)
	}
	var resp struct {
		Body struct {
			Response struct {
				Status struct {
					Position struct {
						PanTilt struct {
							X float64 `xml:"x,attr"`
							Y float64 `xml:"y,attr"`
						} `xml:"PanTilt"`
						Zoom struct {
							X float64 `xml:"x,attr"`
						} `xml:"Zoom"`
					} `xml:"Position"`
					MoveStatus struct {
						PanTilt string `xml:"PanTilt"`
						Zoom    string `xml:"Zoom"`
					} `xml:"MoveStatus"`
				} `xml:"PTZStatus"`
			} `xml:"GetStatusResponse"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal(data, &resp); err != nil {
		return PTZStatus{}, fmt.Errorf("ONVIF GetStatus: разбор ответа: %w", err)
	}
	s := resp.Body.Response.Status
	ptState := strings.TrimSpace(s.MoveStatus.PanTilt)
	zoomState := strings.TrimSpace(s.MoveStatus.Zoom)
	return PTZStatus{
		Pan:          s.Position.PanTilt.X,
		Tilt:         s.Position.PanTilt.Y,
		Zoom:         s.Position.Zoom.X,
		Moving:       isMoving(ptState) || isMoving(zoomState),
		PanTiltState: ptState,
		ZoomState:    zoomState,
	}, nil
}

func isMoving(state string) bool {
	return state != "" && !strings.EqualFold(state, "IDLE")
}

// ContinuousMove starts pan/tilt/zoom motion. The camera keeps moving until
// Stop, its timeout expires, or the application watchdog sends Stop.
func (c *Client) ContinuousMove(ctx context.Context, token string, x, y, zoom float64) error {
	endpoint := c.endpoint(ctx, nsPTZ, "/onvif/ptz_service")
	body := `<tptz:ContinuousMove><tptz:ProfileToken>` + xmlEscape(token) + `</tptz:ProfileToken>` +
		`<tptz:Velocity>` +
		`<tt:PanTilt x="` + formatNumber(x) + `" y="` + formatNumber(y) + `" space="` + velocityPanTiltSpace + `"/>` +
		`<tt:Zoom x="` + formatNumber(zoom) + `" space="` + velocityZoomSpace + `"/>` +
		`</tptz:Velocity><tptz:Timeout>PT2S</tptz:Timeout></tptz:ContinuousMove>`
	if _, err := c.doRaw(ctx, endpoint, nsPTZ+"/ContinuousMove", body); err != nil {
		return fmt.Errorf("ONVIF ContinuousMove: %w", err)
	}
	return nil
}

// Stop stops pan/tilt and zoom motion.
func (c *Client) Stop(ctx context.Context, token string) error {
	endpoint := c.endpoint(ctx, nsPTZ, "/onvif/ptz_service")
	body := `<tptz:Stop><tptz:ProfileToken>` + xmlEscape(token) + `</tptz:ProfileToken>` +
		`<tptz:PanTilt>true</tptz:PanTilt><tptz:Zoom>true</tptz:Zoom></tptz:Stop>`
	if _, err := c.doRaw(ctx, endpoint, nsPTZ+"/Stop", body); err != nil {
		return fmt.Errorf("ONVIF Stop: %w", err)
	}
	return nil
}

// GotoHomePosition moves the camera to its configured home position.
func (c *Client) GotoHomePosition(ctx context.Context, token string) error {
	endpoint := c.endpoint(ctx, nsPTZ, "/onvif/ptz_service")
	body := `<tptz:GotoHomePosition><tptz:ProfileToken>` + xmlEscape(token) + `</tptz:ProfileToken></tptz:GotoHomePosition>`
	if _, err := c.doRaw(ctx, endpoint, nsPTZ+"/GotoHomePosition", body); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("ONVIF GotoHomePosition: %w", err)
	}
	return nil
}
