package main

import (
	"context"
	"sync"
	"time"
)

// A process is leased to just one request. Reuse never reuses a session,
// an MCP server, an approval, or a chat transcript. The scope is a random
// per-chat ID which never enters persisted/synced chat state.
type gooseWorker struct {
	p                 *gooseProc
	bin, model, scope string
	info              gooseInfo
	turns             int
	lastSession       string
	timer             *time.Timer
}
type gooseProcessCache struct {
	sync.Mutex
	idle   *gooseWorker
	closed bool
}

var goosePool gooseProcessCache

func (pool *gooseProcessCache) take(bin, model, scope string) *gooseWorker {
	if scope == "" {
		return nil
	}
	pool.Lock()
	w := pool.idle
	pool.idle = nil
	if w != nil {
		w.timer.Stop()
	}
	pool.Unlock()
	if w == nil {
		return nil
	}
	if w.bin != bin || w.model != model || w.scope != scope || w.turns >= 32 {
		go w.p.close()
		return nil
	}
	return w
}
func (pool *gooseProcessCache) put(w *gooseWorker) {
	pool.Lock()
	if pool.closed {
		pool.Unlock()
		w.p.close()
		return
	}
	old := pool.idle
	if old != nil {
		old.timer.Stop()
	}
	pool.idle = w
	var timer *time.Timer
	timer = time.AfterFunc(3*time.Minute, func() {
		pool.Lock()
		if pool.idle != w || w.timer != timer {
			pool.Unlock()
			return
		}
		pool.idle = nil
		pool.Unlock()
		w.p.close()
	})
	w.timer = timer
	pool.Unlock()
	if old != nil {
		go old.p.close()
	}
}
func (pool *gooseProcessCache) drop(scope string, shutdown bool) {
	pool.Lock()
	if shutdown {
		pool.closed = true
	}
	w := pool.idle
	if w == nil || (!shutdown && w.scope != scope) {
		pool.Unlock()
		return
	}
	pool.idle = nil
	w.timer.Stop()
	pool.Unlock()
	w.p.close()
}
func (w *gooseWorker) finish(ctx context.Context, sid string) bool {
	c := w.p.conn
	c.tools = nil
	c.onRequest = nil
	c.session = ""
	if w.scope == "" || ctx.Err() != nil {
		return false
	}
	closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	id, err := c.send("session/close", map[string]string{"sessionId": sid})
	if err != nil {
		return false
	}
	if _, err = c.await(closeCtx, id, 2*time.Second, nil); err != nil {
		return false
	}
	w.turns++
	w.lastSession = sid
	return true
}
