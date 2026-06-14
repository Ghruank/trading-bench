// Package hub is a minimal WebSocket fan-out. A single run-loop goroutine owns
// the client set, so register / unregister / broadcast are all serialized —
// concurrent Broadcast calls (e.g. leaderboard changes vs. status updates) can
// never race on a client's send channel.
package hub

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = (pongWait * 9) / 10
	clientSendBuf  = 16
	broadcastBuf   = 64
	maxMessageSize = 1 << 20
)

// Hub fans out frames to all connected clients.
type Hub struct {
	register   chan *client
	unregister chan *client
	broadcast  chan []byte
	clients    map[*client]struct{}
	count      atomic.Int64
}

// New returns a Hub. Call Run before serving connections.
func New() *Hub {
	return &Hub{
		register:   make(chan *client),
		unregister: make(chan *client),
		broadcast:  make(chan []byte, broadcastBuf),
		clients:    make(map[*client]struct{}),
	}
}

// Run owns all client-set mutations until ctx is cancelled.
func (h *Hub) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-h.register:
			h.clients[c] = struct{}{}
			h.count.Store(int64(len(h.clients)))
		case c := <-h.unregister:
			h.drop(c)
		case frame := <-h.broadcast:
			for c := range h.clients {
				select {
				case c.send <- frame:
				default:
					// Slow client: drop rather than stall the broadcast.
					h.drop(c)
				}
			}
		}
	}
}

// drop removes a client and closes its send channel exactly once (the map
// membership check guards against double-close).
func (h *Hub) drop(c *client) {
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
		h.count.Store(int64(len(h.clients)))
	}
}

// Broadcast queues a frame for delivery to all clients. Non-blocking: if the
// broadcast buffer is full the frame is dropped (a newer snapshot will follow).
func (h *Hub) Broadcast(frame []byte) {
	select {
	case h.broadcast <- frame:
	default:
		slog.Warn("ws broadcast buffer full — dropping frame")
	}
}

// ClientCount reports the number of connected clients.
func (h *Hub) ClientCount() int { return int(h.count.Load()) }

// Add registers a connection, queues its initial frame, and runs its pumps
// until it disconnects. Blocks for the connection's lifetime.
func (h *Hub) Add(conn *websocket.Conn, initial []byte) {
	c := &client{conn: conn, send: make(chan []byte, clientSendBuf)}
	c.send <- initial // pre-load the snapshot while the buffer is empty
	go c.writePump()

	// Register only after the write pump is running, so a burst of broadcasts
	// can never fill the buffer and block before anyone is draining it.
	h.register <- c
	c.readPump() // blocks until the peer disconnects
	h.unregister <- c
}

// client is a single WebSocket connection.
type client struct {
	conn *websocket.Conn
	send chan []byte
}

// readPump drains incoming frames so control frames (pong, close) are handled,
// and returns when the peer goes away.
func (c *client) readPump() {
	defer func() { _ = c.conn.Close() }()
	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

// writePump writes queued frames plus periodic pings, and exits when the hub
// closes the send channel.
func (c *client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case frame, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok { // hub dropped this client
				_ = c.conn.WriteMessage(websocket.CloseMessage, nil)
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, frame); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
