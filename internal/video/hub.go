package video

import (
	"sync"
	"time"
)

// Hub stores the latest frame and fans it out to subscribers. A slow
// subscriber keeps only the newest frame (drop-old).
type Hub struct {
	mu    sync.Mutex
	frame []byte
	at    time.Time
	subs  map[chan []byte]struct{}
}

// NewHub creates an empty frame hub.
func NewHub() *Hub {
	return &Hub{subs: make(map[chan []byte]struct{})}
}

// Publish stores the frame and sends it to every subscriber.
func (h *Hub) Publish(jpeg []byte) {
	if len(jpeg) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.frame = jpeg
	h.at = time.Now()
	for ch := range h.subs {
		select {
		case ch <- jpeg:
		default:
			// Replace the stale buffered frame with the newest one.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- jpeg:
			default:
			}
		}
	}
}

// Subscribe registers a subscriber. The returned channel has capacity 1 and
// is never closed; call the cancel function to unsubscribe.
func (h *Hub) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 1)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			h.mu.Unlock()
		})
	}
	return ch, cancel
}

// Last returns the latest frame and its publish time.
func (h *Hub) Last() ([]byte, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.frame, h.at
}

// Clear drops the stored frame, e.g. when the pipeline stops.
func (h *Hub) Clear() {
	h.mu.Lock()
	h.frame = nil
	h.at = time.Time{}
	h.mu.Unlock()
}
