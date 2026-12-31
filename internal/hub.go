package internal

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Hub manages WebSocket connections grouped by job ID.
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*websocket.Conn]*sync.Mutex
}

func NewHub() *Hub {
	return &Hub{
		clients: make(map[string]map[*websocket.Conn]*sync.Mutex),
	}
}

// Register adds a connection to the job's subscriber set.
func (h *Hub) Register(jobID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients[jobID] == nil {
		h.clients[jobID] = make(map[*websocket.Conn]*sync.Mutex)
	}
	h.clients[jobID][conn] = &sync.Mutex{}
}

// Unregister removes a connection and closes it.
func (h *Hub) Unregister(jobID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if conns, ok := h.clients[jobID]; ok {
		delete(conns, conn)
		if len(conns) == 0 {
			delete(h.clients, jobID)
		}
	}
	conn.Close()
}

// Broadcast sends a JSON-serialisable message to all clients of a job.
func (h *Hub) Broadcast(jobID string, msg any) {
	h.mu.RLock()
	conns := make(map[*websocket.Conn]*sync.Mutex, len(h.clients[jobID]))
	for conn, writer := range h.clients[jobID] {
		conns[conn] = writer
	}
	h.mu.RUnlock()

	for conn, writer := range conns {
		writer.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		err := conn.WriteJSON(msg)
		writer.Unlock()
		if err != nil {
			h.Unregister(jobID, conn)
		}
	}
}
