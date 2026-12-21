package onvif

import (
	"strings"
	"testing"
)

func TestAuthorizeRTSPURL(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "xm placeholder url from onvif",
			raw:  "rtsp://192.168.0.25:554/user=admin_password=tlJwpbo6_channel=0_stream=0&onvif=0.sdp?real_stream ",
			want: "rtsp://tester:test-secret-42@192.168.0.25:554/user=tester_password=test-secret-42_channel=0_stream=0.sdp?real_stream",
		},
		{
			name: "empty raw falls back to default xm url",
			raw:  "",
			want: "rtsp://tester:test-secret-42@192.168.0.25:554/user=tester_password=test-secret-42_channel=0_stream=0.sdp?real_stream",
		},
		{
			name: "generic camera url gets userinfo",
			raw:  "rtsp://192.168.0.25:554/cam/realmonitor?channel=1&subtype=0",
			want: "rtsp://tester:test-secret-42@192.168.0.25:554/cam/realmonitor?channel=1&subtype=0",
		},
		{
			name: "existing userinfo is replaced",
			raw:  "rtsps://old:old@cam.local/live",
			want: "rtsps://tester:test-secret-42@cam.local/live",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := AuthorizeRTSPURL(tc.raw, "192.168.0.25", 554, testUser, testPass)
			if err != nil {
				t.Fatalf("AuthorizeRTSPURL: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAuthorizeRTSPURLEscapesSpecialCharacters(t *testing.T) {
	got, err := AuthorizeRTSPURL("rtsp://cam.local/live", "cam.local", 554, "a@b", "p:w/ord")
	if err != nil {
		t.Fatalf("AuthorizeRTSPURL: %v", err)
	}
	want := "rtsp://a%40b:p%3Aw%2Ford@cam.local/live"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAuthorizeRTSPURLRejectsBadScheme(t *testing.T) {
	if _, err := AuthorizeRTSPURL("http://cam.local/live", "cam.local", 554, testUser, testPass); err == nil {
		t.Fatal("expected scheme error")
	}
	if _, err := AuthorizeRTSPURL("rtsp:///live", "cam.local", 554, testUser, testPass); err == nil {
		t.Fatal("expected missing host error")
	}
}

func TestAuthorizeRTSPURLParseErrorRedactsPassword(t *testing.T) {
	_, err := AuthorizeRTSPURL("rtsp://u:sup3rsecret@host/%zz", "host", 554, "u", "sup3rsecret")
	if err == nil {
		t.Fatal("expected parse error")
	}
	if strings.Contains(err.Error(), "sup3rsecret") {
		t.Fatalf("error leaks password: %v", err)
	}
}

func TestDefaultRTSPURL(t *testing.T) {
	got := DefaultRTSPURL("192.168.0.25", 555, "u", "p")
	want := "rtsp://u:p@192.168.0.25:555/user=u_password=p_channel=0_stream=0.sdp?real_stream"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
