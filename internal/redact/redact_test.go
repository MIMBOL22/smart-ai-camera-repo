package redact

import "testing"

func TestURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "rtsp userinfo",
			in:   "rtsp://tester:test-secret-42@192.168.0.25:554/live",
			want: "rtsp://***@192.168.0.25:554/live",
		},
		{
			name: "http userinfo in sentence",
			in:   "dial failed: http://u:p@host/path?x=1",
			want: "dial failed: http://***@host/path?x=1",
		},
		{
			name: "xm credentials in path",
			in:   "rtsp://u:p@192.168.0.25:554/user=u_password=secret_channel=0_stream=0.sdp?real_stream",
			want: "rtsp://***@192.168.0.25:554/user=***_password=***_channel=0_stream=0.sdp?real_stream",
		},
		{
			name: "xm credentials without userinfo",
			in:   "rtsp://192.168.0.25:554/user=admin_password=tlJwpbo6_channel=0_stream=0.sdp",
			want: "rtsp://192.168.0.25:554/user=***_password=***_channel=0_stream=0.sdp",
		},
		{
			name: "query password",
			in:   "http://host/x?user=bob&password=secret&channel=0",
			want: "http://host/x?user=bob&password=***&channel=0",
		},
		{
			name: "query pwd first",
			in:   "http://host/x?pwd=secret",
			want: "http://host/x?pwd=***",
		},
		{
			name: "no credentials",
			in:   "ffmpeg exited with status 1",
			want: "ffmpeg exited with status 1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := URL(tc.in); got != tc.want {
				t.Fatalf("URL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTextRedactsSecretsEverywhere(t *testing.T) {
	in := "boom: s3cret at rtsp://u:s3cret@host/user=u_password=s3cret_channel=0.sdp?real_stream (s3cret)"
	want := "boom: *** at rtsp://***@host/user=***_password=***_channel=0.sdp?real_stream (***)"
	if got := Text(in, "s3cret"); got != want {
		t.Fatalf("Text() = %q, want %q", got, want)
	}
}

func TestTextIgnoresEmptySecrets(t *testing.T) {
	in := "plain text"
	if got := Text(in, "", " "); got != in {
		t.Fatalf("Text() = %q, want %q", got, in)
	}
}
