package video

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type chunkReader struct {
	data []byte
	max  int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := r.max
	if n <= 0 || n > len(p) {
		n = len(p)
	}
	if n > len(r.data) {
		n = len(r.data)
	}
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func testJPEG(payload ...byte) []byte {
	out := []byte{0xFF, 0xD8}
	out = append(out, payload...)
	out = append(out, 0xFF, 0xD9)
	return out
}

func TestSplitJPEGFramesAcrossChunks(t *testing.T) {
	f1 := testJPEG(0x11, 0x22, 0x33)
	f2 := testJPEG(0x44, 0xFF, 0x00, 0x55)
	stream := append([]byte{0x00, 0x99, 0xAA}, f1...)
	stream = append(stream, f2...)

	for _, max := range []int{1, 2, 3, 7, 4096} {
		var got [][]byte
		err := splitJPEG(&chunkReader{data: append([]byte(nil), stream...), max: max}, 1024, func(b []byte) error {
			got = append(got, append([]byte(nil), b...))
			return nil
		})
		if err != nil {
			t.Fatalf("max chunk %d: splitJPEG: %v", max, err)
		}
		if len(got) != 2 || !bytes.Equal(got[0], f1) || !bytes.Equal(got[1], f2) {
			t.Fatalf("max chunk %d: got %d frames: %x", max, len(got), got)
		}
	}
}

func TestSplitJPEGMultipleFramesInOneChunk(t *testing.T) {
	f1 := testJPEG(0x01)
	f2 := testJPEG(0x02)
	f3 := testJPEG(0x03)
	stream := append(append(append([]byte{}, f1...), f2...), f3...)
	var got [][]byte
	err := splitJPEG(bytes.NewReader(stream), 1024, func(b []byte) error {
		got = append(got, append([]byte(nil), b...))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !bytes.Equal(got[0], f1) || !bytes.Equal(got[1], f2) || !bytes.Equal(got[2], f3) {
		t.Fatalf("got %d frames", len(got))
	}
}

func TestSplitJPEGRejectsOversizedFrame(t *testing.T) {
	big := testJPEG(bytes.Repeat([]byte{0x42}, 50)...)
	err := splitJPEG(&chunkReader{data: big, max: 4}, 16, func([]byte) error { return nil })
	if err == nil {
		t.Fatal("expected size error")
	}
}

func TestSplitJPEGPropagatesEmitError(t *testing.T) {
	sentinel := errors.New("emit failed")
	err := splitJPEG(bytes.NewReader(testJPEG(1, 2, 3)), 1024, func([]byte) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want sentinel", err)
	}
}

func TestSplitJPEGEmptyAndPartial(t *testing.T) {
	var frames int
	emit := func([]byte) error { frames++; return nil }
	if err := splitJPEG(bytes.NewReader(nil), 1024, emit); err != nil {
		t.Fatalf("empty: %v", err)
	}
	if err := splitJPEG(bytes.NewReader([]byte{0xFF, 0xD8, 0x01, 0x02}), 1024, emit); err != nil {
		t.Fatalf("partial: %v", err)
	}
	if frames != 0 {
		t.Fatalf("frames = %d, want 0", frames)
	}
}
