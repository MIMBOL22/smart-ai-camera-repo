package video

import (
	"bytes"
	"fmt"
	"io"
)

// splitJPEG reads a concatenated JPEG stream and emits complete frames
// (SOI FF D8 ... EOI FF D9). Garbage between frames is skipped. Each emitted
// slice is a fresh copy and may be retained by the caller.
func splitJPEG(r io.Reader, maxBytes int, emit func([]byte) error) error {
	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	soi := []byte{0xFF, 0xD8}
	eoi := []byte{0xFF, 0xD9}

	var (
		buf     []byte
		frame   []byte
		inFrame bool
		chunk   = make([]byte, 32<<10)
		readErr error
	)
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			for {
				if !inFrame {
					i := bytes.Index(buf, soi)
					if i < 0 {
						// Keep a trailing 0xFF: the second SOI byte may arrive next.
						if len(buf) > 0 && buf[len(buf)-1] == 0xFF {
							buf = append(buf[:0], 0xFF)
						} else {
							buf = buf[:0]
						}
						break
					}
					buf = buf[i:]
					frame = append(frame[:0], 0xFF, 0xD8)
					buf = buf[2:]
					inFrame = true
				}

				j := bytes.Index(buf, eoi)
				if j < 0 {
					keep := 0
					if len(buf) > 0 && buf[len(buf)-1] == 0xFF {
						keep = 1
					}
					if len(frame)+len(buf)-keep > maxBytes {
						return fmt.Errorf("JPEG-кадр превысил лимит %d байт", maxBytes)
					}
					frame = append(frame, buf[:len(buf)-keep]...)
					buf = buf[len(buf)-keep:]
					break
				}
				if len(frame)+j+2 > maxBytes {
					return fmt.Errorf("JPEG-кадр превысил лимит %d байт", maxBytes)
				}
				frame = append(frame, buf[:j+2]...)
				out := make([]byte, len(frame))
				copy(out, frame)
				if err := emit(out); err != nil {
					return err
				}
				buf = buf[j+2:]
				frame = frame[:0]
				inFrame = false
			}
		}
		if err != nil {
			readErr = err
			break
		}
	}
	if readErr == io.EOF {
		return nil
	}
	return readErr
}
