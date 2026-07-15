// Package session owns the session lifecycle (SYSTEM_ARCHITECTURE §2 "Session
// manager", §4 data flow): provisioning category-B infra for a scenario run,
// the continuous evaluator, and the in-process event hub feeding the WS layer.
// Import direction: api → session → {scenario, eval} → infra (BACKEND_SPEC §1).
package session

import (
	"encoding/json"
	"sync"
)

// Frame is a typed WS frame payload (BACKEND_SPEC §3). The hub is transport-
// agnostic; the api layer serializes frames onto the websocket.
type Frame struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"-"`
}

// MarshalJSON inlines Data's fields next to "type" so frames look like
// {"type":"eval.update","vector":{...}} as specified in BACKEND_SPEC §3.
func (f Frame) MarshalJSON() ([]byte, error) {
	if len(f.Data) == 0 {
		return json.Marshal(map[string]string{"type": f.Type})
	}
	var m map[string]any
	if err := json.Unmarshal(f.Data, &m); err != nil {
		return nil, err
	}
	m["type"] = f.Type
	return json.Marshal(m)
}

func NewFrame(typ string, payload any) Frame {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(`{}`)
	}
	return Frame{Type: typ, Data: raw}
}

// Hub fans world/eval/clock frames out to per-session subscribers. Terminal
// bytes do NOT go through the hub — each PTY is a dedicated pipe (priority
// rule, BACKEND_SPEC §3.1).
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[chan Frame]struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[string]map[chan Frame]struct{}{}}
}

// Subscribe returns a buffered frame channel and an unsubscribe func.
func (h *Hub) Subscribe(sessionID string) (<-chan Frame, func()) {
	ch := make(chan Frame, 64)
	h.mu.Lock()
	if h.subs[sessionID] == nil {
		h.subs[sessionID] = map[chan Frame]struct{}{}
	}
	h.subs[sessionID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[sessionID], ch)
		h.mu.Unlock()
	}
}

// SubscriberCount reports live workspace connections for a session — the
// sim clock's "user online" signal (SIMULATION_ENGINE §2.3).
func (h *Hub) SubscriberCount(sessionID string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[sessionID])
}

// Publish delivers best-effort: a slow subscriber drops non-terminal frames
// rather than blocking the producer (BACKEND_SPEC §3.1 backpressure rule).
func (h *Hub) Publish(sessionID string, f Frame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[sessionID] {
		select {
		case ch <- f:
		default: // drop for this subscriber
		}
	}
}
