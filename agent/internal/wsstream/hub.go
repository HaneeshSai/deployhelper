// Package wsstream fans out streamed command output lines to any number
// of WebSocket subscribers watching the same job id.
package wsstream

import "sync"

type Line struct {
	JobID  string `json:"jobId"`
	Stream string `json:"stream"` // stdout | stderr | system
	Text   string `json:"text"`
	Done   bool   `json:"done"`
	Code   int    `json:"code,omitempty"`
}

type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[chan Line]struct{}
	// recent keeps the last lines per job so a client connecting slightly
	// late (or reconnecting) still sees the run from the start.
	recent   map[string][]Line
	maxLines int
}

func NewHub() *Hub {
	return &Hub{
		subs:     make(map[string]map[chan Line]struct{}),
		recent:   make(map[string][]Line),
		maxLines: 2000,
	}
}

func (h *Hub) Subscribe(jobID string) (chan Line, []Line) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan Line, 256)
	if h.subs[jobID] == nil {
		h.subs[jobID] = make(map[chan Line]struct{})
	}
	h.subs[jobID][ch] = struct{}{}
	backlog := append([]Line(nil), h.recent[jobID]...)
	return ch, backlog
}

func (h *Hub) Unsubscribe(jobID string, ch chan Line) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if subs, ok := h.subs[jobID]; ok {
		delete(subs, ch)
		close(ch)
		if len(subs) == 0 {
			delete(h.subs, jobID)
		}
	}
}

func (h *Hub) Publish(line Line) {
	h.mu.Lock()
	defer h.mu.Unlock()

	buf := h.recent[line.JobID]
	buf = append(buf, line)
	if len(buf) > h.maxLines {
		buf = buf[len(buf)-h.maxLines:]
	}
	h.recent[line.JobID] = buf

	for ch := range h.subs[line.JobID] {
		select {
		case ch <- line:
		default:
			// slow subscriber, drop rather than block the runner
		}
	}
}

// Forget drops the backlog for a finished job after a little while so
// memory doesn't grow unbounded across many deploys.
func (h *Hub) Forget(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.recent, jobID)
}
