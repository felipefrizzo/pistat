package server

import (
	"net/http"
	"sync"
	"time"
)

const (
	// subscriberQueue is how many frames may be outstanding for one client.
	// A browser on a slow link falls behind; when it does it loses frames
	// rather than slowing the sampler down.
	subscriberQueue = 8

	// heartbeatInterval keeps intermediaries from closing an idle stream.
	heartbeatInterval = 15 * time.Second
)

// Hub fans one encoded frame out to every connected browser.
type Hub struct {
	mu          sync.RWMutex
	subscribers map[chan []byte]struct{}
	dropped     uint64
}

func NewHub() *Hub {
	return &Hub{subscribers: make(map[chan []byte]struct{})}
}

// Publish delivers a frame to every subscriber that can keep up.
//
// It never blocks. The sampler runs this on its own tick, and one stalled
// reader must not delay the next sample for everyone else.
func (h *Hub) Publish(frame []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for subscriber := range h.subscribers {
		select {
		case subscriber <- frame:
		default:
			h.dropped++
		}
	}
}

func (h *Hub) subscribe() chan []byte {
	channel := make(chan []byte, subscriberQueue)

	h.mu.Lock()
	defer h.mu.Unlock()
	h.subscribers[channel] = struct{}{}

	return channel
}

func (h *Hub) unsubscribe(channel chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subscribers, channel)
}

// Subscribers reports the number of connected browsers.
func (h *Hub) Subscribers() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subscribers)
}

// handleStream serves the live tail as Server-Sent Events.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")

	// Without this, a reverse proxy may buffer the stream into uselessness.
	w.Header().Set("X-Accel-Buffering", "no")

	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	frames := s.hub.subscribe()
	defer s.hub.unsubscribe(frames)

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return

		case frame := <-frames:
			if _, err := w.Write(sseEvent(frame)); err != nil {
				return
			}
			flusher.Flush()

		case <-heartbeat.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// sseEvent wraps a JSON frame in the event-stream framing. Frames are single
// line JSON, so no continuation handling is needed.
func sseEvent(frame []byte) []byte {
	event := make([]byte, 0, len(frame)+8)
	event = append(event, "data: "...)
	event = append(event, frame...)
	return append(event, '\n', '\n')
}
