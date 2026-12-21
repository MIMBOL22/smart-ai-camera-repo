package video

import (
	"bytes"
	"fmt"
	"io"
)

// MJPEGContentType is the Content-Type for the multipart MJPEG stream.
const MJPEGContentType = "multipart/x-mixed-replace; boundary=frame"

// WriteMJPEGPart writes one multipart JPEG part.
func WriteMJPEGPart(w io.Writer, jpeg []byte) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpeg))
	buf.Write(jpeg)
	buf.WriteString("\r\n")
	_, err := w.Write(buf.Bytes())
	return err
}
