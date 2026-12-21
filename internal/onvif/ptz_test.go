package onvif

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type recordedCall struct {
	path   string
	body   string
	action string
}

func ptzTestServer(t *testing.T, responder func(action string, body []byte) (int, string)) (*httptest.Server, *[]recordedCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		action := strings.Trim(r.Header.Get("SOAPAction"), `"`)
		mu.Lock()
		calls = append(calls, recordedCall{path: r.URL.Path, body: string(body), action: action})
		mu.Unlock()
		if action == nsDevice+"/GetServices" {
			io.WriteString(w, servicesBody(r.Host))
			return
		}
		code, resp := responder(action, body)
		if code == 0 {
			code = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
		w.WriteHeader(code)
		io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func callsFor(calls []recordedCall, suffix string) []recordedCall {
	var out []recordedCall
	for _, c := range calls {
		if strings.HasSuffix(c.action, suffix) {
			out = append(out, c)
		}
	}
	return out
}

func TestGetStatus(t *testing.T) {
	srv, _ := ptzTestServer(t, func(action string, body []byte) (int, string) {
		if action != nsPTZ+"/GetStatus" {
			t.Errorf("action = %q", action)
		}
		if !strings.Contains(string(body), `<tptz:ProfileToken>000</tptz:ProfileToken>`) {
			t.Errorf("body = %s", body)
		}
		return 200, soapWrap(`<tptz:GetStatusResponse><tptz:PTZStatus><tt:Position><tt:PanTilt x="0.25" y="-0.5" space="http://www.onvif.org/ver10/tptz/PanTiltSpaces/PositionGenericSpace"/><tt:Zoom x="0.75" space="http://www.onvif.org/ver10/tptz/ZoomSpaces/PositionGenericSpace"/></tt:Position><tt:MoveStatus><tt:PanTilt>PANNING</tt:PanTilt><tt:Zoom>IDLE</tt:Zoom></tt:MoveStatus><tt:UtcTime>2026-12-19T17:00:00Z</tt:UtcTime></tptz:PTZStatus></tptz:GetStatusResponse>`)
	})

	st, err := newTestClient(t, srv, testUser, testPass).GetStatus(context.Background(), "000")
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if st.Pan != 0.25 || st.Tilt != -0.5 || st.Zoom != 0.75 || !st.Moving || st.PanTiltState != "PANNING" || st.ZoomState != "IDLE" {
		t.Fatalf("status = %+v", st)
	}
}

func TestGetStatusIdleZeros(t *testing.T) {
	srv, _ := ptzTestServer(t, func(action string, body []byte) (int, string) {
		return 200, soapWrap(`<tptz:GetStatusResponse><tptz:PTZStatus><tt:Position><tt:PanTilt x="0.0" y="0.0"/><tt:Zoom x="0.0"/></tt:Position><tt:MoveStatus><tt:PanTilt>IDLE</tt:PanTilt><tt:Zoom>IDLE</tt:Zoom></tt:MoveStatus></tptz:PTZStatus></tptz:GetStatusResponse>`)
	})

	st, err := newTestClient(t, srv, testUser, testPass).GetStatus(context.Background(), "000")
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if st.Pan != 0 || st.Tilt != 0 || st.Zoom != 0 || st.Moving {
		t.Fatalf("status = %+v", st)
	}
}

func TestContinuousMoveStopHomeRequests(t *testing.T) {
	srv, calls := ptzTestServer(t, func(action string, body []byte) (int, string) {
		switch action {
		case nsPTZ + "/ContinuousMove":
			return 200, soapWrap(`<tptz:ContinuousMoveResponse/>`)
		case nsPTZ + "/Stop":
			return 200, soapWrap(`<tptz:StopResponse/>`)
		case nsPTZ + "/GotoHomePosition":
			return 200, soapWrap(`<tptz:GotoHomePositionResponse/>`)
		}
		t.Errorf("unexpected action %q", action)
		return 500, ""
	})
	client := newTestClient(t, srv, testUser, testPass)
	ctx := context.Background()

	if err := client.ContinuousMove(ctx, "000", 0.6, -0.5, 0.25); err != nil {
		t.Fatalf("ContinuousMove: %v", err)
	}
	if err := client.Stop(ctx, "000"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := client.GotoHomePosition(ctx, "000"); err != nil {
		t.Fatalf("GotoHomePosition: %v", err)
	}

	moves := callsFor(*calls, "/ContinuousMove")
	if len(moves) != 1 {
		t.Fatalf("ContinuousMove calls = %d", len(moves))
	}
	move := moves[0]
	if move.path != "/onvif/ptz_service" {
		t.Errorf("move path = %q", move.path)
	}
	for _, want := range []string{
		`<tptz:ProfileToken>000</tptz:ProfileToken>`,
		`<tt:PanTilt x="0.6" y="-0.5" space="http://www.onvif.org/ver10/tptz/PanTiltSpaces/VelocityGenericSpace"/>`,
		`<tt:Zoom x="0.25" space="http://www.onvif.org/ver10/tptz/ZoomSpaces/VelocityGenericSpace"/>`,
		`<tptz:Timeout>PT2S</tptz:Timeout>`,
	} {
		if !strings.Contains(move.body, want) {
			t.Errorf("move body missing %q\n%s", want, move.body)
		}
	}

	stops := callsFor(*calls, "/Stop")
	if len(stops) != 1 {
		t.Fatalf("Stop calls = %d", len(stops))
	}
	for _, want := range []string{
		`<tptz:ProfileToken>000</tptz:ProfileToken>`,
		`<tptz:PanTilt>true</tptz:PanTilt>`,
		`<tptz:Zoom>true</tptz:Zoom>`,
	} {
		if !strings.Contains(stops[0].body, want) {
			t.Errorf("stop body missing %q\n%s", want, stops[0].body)
		}
	}

	homes := callsFor(*calls, "/GotoHomePosition")
	if len(homes) != 1 || !strings.Contains(homes[0].body, `<tptz:ProfileToken>000</tptz:ProfileToken>`) {
		t.Fatalf("home calls = %+v", homes)
	}
}

func TestPTZCommandErrorIncludesFaultAndHidesPassword(t *testing.T) {
	srv, _ := ptzTestServer(t, func(action string, body []byte) (int, string) {
		return 400, `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body><s:Fault><s:Reason><s:Text>PTZ busy for ` + testPass + `</s:Text></s:Reason></s:Fault></s:Body></s:Envelope>`
	})
	err := newTestClient(t, srv, testUser, testPass).ContinuousMove(context.Background(), "000", 1, 0, 0)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "PTZ busy") || strings.Contains(err.Error(), testPass) {
		t.Fatalf("unexpected error: %q", err.Error())
	}
}
