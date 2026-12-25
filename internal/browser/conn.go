package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// errClosed is what a call answers once the browser has gone.
var errClosed = errors.New("June's browser has closed")

// message is one DevTools message in either direction.
type message struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// conn speaks DevTools over the browser's private pipe, where each message ends in a zero byte.
type conn struct {
	w       io.WriteCloser
	onEvent func(message)
	closed  chan struct{}

	mu      sync.Mutex
	next    int64
	waiting map[int64]chan message
}

func newConn(r io.Reader, w io.WriteCloser, onEvent func(message)) *conn {
	c := &conn{w: w, onEvent: onEvent, closed: make(chan struct{}), waiting: map[int64]chan message{}}
	go c.read(bufio.NewReader(r))
	return c
}

// read hands each answer to its caller and each event to onEvent, which must not block.
func (c *conn) read(r *bufio.Reader) {
	defer close(c.closed)
	for {
		raw, err := r.ReadBytes(0)
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(raw[:len(raw)-1], &m) != nil {
			continue
		}
		if m.ID == 0 {
			c.onEvent(m)
			continue
		}
		c.mu.Lock()
		ch := c.waiting[m.ID]
		delete(c.waiting, m.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
}

// call runs one DevTools method. Input: the page session ("" for the browser itself), the method, its parameters, and where to decode the result, which may be nil.
func (c *conn) call(ctx context.Context, session, method string, params map[string]any, out any) error {
	return c.send(session, method, params)(ctx, out)
}

// send puts one DevTools method on the pipe without waiting. Output: the function that waits for its answer, which must be called.
func (c *conn) send(session, method string, params map[string]any) func(ctx context.Context, out any) error {
	failed := func(err error) func(context.Context, any) error {
		return func(context.Context, any) error { return err }
	}
	if params == nil {
		params = map[string]any{}
	}
	args, err := json.Marshal(params)
	if err != nil {
		return failed(err)
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.waiting[id] = ch
	raw, err := json.Marshal(message{ID: id, Method: method, SessionID: session, Params: args})
	if err == nil {
		_, err = c.w.Write(append(raw, 0))
	}
	c.mu.Unlock()
	if err != nil {
		return failed(errClosed)
	}
	return func(ctx context.Context, out any) error {
		defer func() {
			c.mu.Lock()
			delete(c.waiting, id)
			c.mu.Unlock()
		}()
		select {
		case m := <-ch:
			if m.Error != nil {
				return fmt.Errorf("%s: %s", method, m.Error.Message)
			}
			if out == nil {
				return nil
			}
			return json.Unmarshal(m.Result, out)
		case <-c.closed:
			return errClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
