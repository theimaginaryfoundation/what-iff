// Package cdp is a small Chrome DevTools Protocol client: one WebSocket to a browser, any number
// of flattened target sessions on it, commands and events. It covers what internal/browser needs
// and nothing more; the commands themselves are plain JSON, named as the protocol names them.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// maxMessageBytes bounds one message from the browser. A full-page accessibility tree is the
// largest thing asked for; a page cannot make the server buffer more than this.
const maxMessageBytes = 32 << 20

// ErrClosed is returned by calls on a connection that has ended.
var ErrClosed = errors.New("browser connection closed")

// Error is an error the browser answered a command with.
type Error struct {
	Method  string
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s (%d)", e.Method, e.Message, e.Code) }

// Event is one protocol event. SessionID is empty for the browser itself.
type Event struct {
	SessionID string
	Method    string
	Params    json.RawMessage
}

// Conn is a connection to a browser. It is safe for concurrent use.
type Conn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan reply
	handlers map[int]func(Event)
	nextH    int
	err      error

	done chan struct{}
}

type reply struct {
	result json.RawMessage
	err    *Error
}

type message struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// Dial connects to a browser's WebSocket debugger URL. header carries the host's credentials, if
// it needs any.
func Dial(ctx context.Context, url string, header http.Header) (*Conn, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, ReadBufferSize: 64 << 10, WriteBufferSize: 16 << 10}
	ws, resp, err := dialer.DialContext(ctx, url, header)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("connect to browser: HTTP %d: %w", resp.StatusCode, err)
		}
		return nil, fmt.Errorf("connect to browser: %w", err)
	}
	ws.SetReadLimit(maxMessageBytes)
	c := &Conn{ws: ws, pending: map[int64]chan reply{}, handlers: map[int]func(Event){}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *Conn) read() {
	for {
		var m message
		if err := c.ws.ReadJSON(&m); err != nil {
			c.end(fmt.Errorf("%w: %v", ErrClosed, err))
			return
		}
		if m.ID != 0 {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- reply{result: m.Result, err: m.Error}
			}
			continue
		}
		c.mu.Lock()
		handlers := make([]func(Event), 0, len(c.handlers))
		for _, h := range c.handlers {
			handlers = append(handlers, h)
		}
		c.mu.Unlock()
		for _, h := range handlers {
			h(Event{SessionID: m.SessionID, Method: m.Method, Params: m.Params})
		}
	}
}

func (c *Conn) end(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	c.mu.Unlock()
	close(c.done)
	_ = c.ws.Close()
}

// Close ends the connection. The browser, its tabs and other clients are left alone.
func (c *Conn) Close() { c.end(ErrClosed) }

// Done is closed when the connection has ended.
func (c *Conn) Done() <-chan struct{} { return c.done }

// OnEvent calls h for every event until the returned function is called. h runs on the read loop:
// it must not block or make calls on this connection.
func (c *Conn) OnEvent(h func(Event)) (remove func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.nextH
	c.nextH++
	c.handlers[id] = h
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.handlers, id)
	}
}

func encode(method string, params any) (json.RawMessage, error) {
	if params == nil {
		return json.RawMessage("{}"), nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("%s: encode: %w", method, err)
	}
	return raw, nil
}

func (c *Conn) write(m message) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return c.ws.WriteJSON(m)
}

// Post sends method without waiting for its answer, which is dropped. Commands keep the order they
// are sent in. It is for input: a click that opens a message box isn't answered until the box is.
func (c *Conn) Post(sessionID, method string, params any) error {
	raw, err := encode(method, params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.err != nil {
		defer c.mu.Unlock()
		return c.err
	}
	c.nextID++
	id := c.nextID
	c.mu.Unlock()
	if err := c.write(message{ID: id, SessionID: sessionID, Method: method, Params: raw}); err != nil {
		c.end(fmt.Errorf("%w: %v", ErrClosed, err))
		return err
	}
	return nil
}

// Call runs method in the target session (empty for the browser itself) and decodes its result
// into out, which may be nil.
func (c *Conn) Call(ctx context.Context, sessionID, method string, params, out any) error {
	raw, err := encode(method, params)
	if err != nil {
		return err
	}
	ch := make(chan reply, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.write(message{ID: id, SessionID: sessionID, Method: method, Params: raw}); err != nil {
		c.end(fmt.Errorf("%w: %v", ErrClosed, err))
	}

	select {
	case r := <-ch:
		if r.err != nil {
			r.err.Method = method
			return r.err
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(r.result, out); err != nil {
			return fmt.Errorf("%s: decode: %w", method, err)
		}
		return nil
	case <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.err
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}
