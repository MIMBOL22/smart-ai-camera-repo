package video

import (
	"bytes"
	"testing"
	"time"
)

func TestHubDeliversToAllSubscribers(t *testing.T) {
	h := NewHub()
	ch1, cancel1 := h.Subscribe()
	defer cancel1()
	ch2, cancel2 := h.Subscribe()
	defer cancel2()

	frame := []byte{1, 2, 3}
	h.Publish(frame)
	for i, ch := range []<-chan []byte{ch1, ch2} {
		select {
		case got := <-ch:
			if !bytes.Equal(got, frame) {
				t.Fatalf("subscriber %d got %v", i, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("subscriber %d timed out", i)
		}
	}
}

func TestHubDropOldKeepsLatestFrame(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe()
	defer cancel()

	h.Publish([]byte("one"))
	h.Publish([]byte("two"))
	h.Publish([]byte("three"))

	select {
	case got := <-ch:
		if string(got) != "three" {
			t.Fatalf("got %q, want latest frame", got)
		}
	default:
		t.Fatal("no frame delivered")
	}
}

func TestHubUnsubscribeAndLastClear(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe()
	h.Publish([]byte("frame"))
	if last, at := h.Last(); string(last) != "frame" || at.IsZero() {
		t.Fatalf("Last = %q, %v", last, at)
	}
	<-ch

	cancel()
	cancel() // idempotent
	h.Publish([]byte("after"))
	select {
	case got := <-ch:
		t.Fatalf("unsubscribed channel received %q", got)
	default:
	}

	h.Clear()
	if last, at := h.Last(); last != nil || !at.IsZero() {
		t.Fatalf("after Clear: Last = %q, %v", last, at)
	}
}

func TestHubIgnoresEmptyFrame(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe()
	defer cancel()
	h.Publish(nil)
	h.Publish([]byte{})
	if last, _ := h.Last(); last != nil {
		t.Fatalf("empty publish changed last frame: %v", last)
	}
	select {
	case got := <-ch:
		t.Fatalf("empty frame delivered: %v", got)
	default:
	}
}
