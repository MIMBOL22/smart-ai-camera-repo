package video

import (
	"bytes"
	"testing"
)

func TestWriteMJPEGPart(t *testing.T) {
	jpeg := []byte{0xFF, 0xD8, 0x01, 0x02, 0xFF, 0xD9}
	var buf bytes.Buffer
	if err := WriteMJPEGPart(&buf, jpeg); err != nil {
		t.Fatal(err)
	}
	want := "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: 6\r\n\r\n\xff\xd8\x01\x02\xff\xd9\r\n"
	if buf.String() != want {
		t.Fatalf("part = %q, want %q", buf.String(), want)
	}
	if MJPEGContentType != "multipart/x-mixed-replace; boundary=frame" {
		t.Fatalf("MJPEGContentType = %q", MJPEGContentType)
	}
}
