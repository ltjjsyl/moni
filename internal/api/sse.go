package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type sseClient struct {
	ch chan []byte
}

// SSEHub fans out real-time backend events to all connected EventSource clients.
type SSEHub struct {
	mu      sync.RWMutex
	clients map[*sseClient]struct{}
}

func NewSSEHub() *SSEHub {
	return &SSEHub{
		clients: make(map[*sseClient]struct{}),
	}
}

func (h *SSEHub) Broadcast(eventType string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	frame := formatSSEFrame(eventType, data)

	h.mu.RLock()
	for c := range h.clients {
		select {
		case c.ch <- frame:
		default:
			// Drop slow client frame rather than blocking backend workers
		}
	}
	h.mu.RUnlock()
}

func (h *SSEHub) ServeHTTP(w http.ResponseWriter, r *http.Request, initialState any) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	c := &sseClient{ch: make(chan []byte, 64)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
	}()

	// Emit immediate state_sync upon connect
	if initialState != nil {
		if data, err := json.Marshal(initialState); err == nil {
			_, _ = w.Write(formatSSEFrame("state_sync", data))
			flusher.Flush()
		}
	}

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case frame := <-c.ch:
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := w.Write([]byte(": keepalive\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func formatSSEFrame(eventType string, jsonData []byte) []byte {
	return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", eventType, string(jsonData)))
}
