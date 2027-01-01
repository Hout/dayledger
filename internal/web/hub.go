package web

import (
	"context"
	"sync"
	"time"

	"github.com/Hout/dayledger/internal/civil"
	"github.com/Hout/dayledger/internal/store"
)

// hub watches the journal from one connection of its own and wakes every request
// that waits for a change. A stamp moves with every logged change and history
// event, and with the date, so a page left open over midnight hears of it.
type hub struct {
	mu      sync.Mutex
	stamp   string
	changed chan struct{}
	stop    chan struct{}
	closed  sync.Once
	done    chan struct{}
}

func newHub(opts Options, today func() civil.Date) *hub {
	h := &hub{changed: make(chan struct{}), stop: make(chan struct{}), done: make(chan struct{})}
	ready := make(chan struct{})
	go h.watch(opts, today, ready)
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
	}
	return h
}

func (h *hub) watch(opts Options, today func() civil.Date, ready chan struct{}) {
	defer close(h.done)
	var once sync.Once
	signal := func() { once.Do(func() { close(ready) }) }
	defer signal()
	w := &watcher{hub: h, opts: opts, today: today}
	defer w.close()
	for {
		w.step()
		signal()
		select {
		case <-h.stop:
			return
		case <-time.After(opts.Poll):
		}
	}
}

// watcher is the connection of the hub and what it has seen of the journal.
type watcher struct {
	hub       *hub
	opts      Options
	today     func() civil.Date
	feed      *store.Feed
	seen, day string
}

func (w *watcher) close() {
	if w.feed != nil {
		_ = w.feed.Close()
	}
}

// step opens the feed when it can and publishes a new stamp when something moved.
// It reads again at the next round after a failure, so seen only moves after a
// good read.
func (w *watcher) step() {
	if w.feed == nil && fileExists(w.opts.Path) {
		if opened, err := store.NewFeed(w.opts.Path); err == nil {
			w.feed = opened
		}
	}
	if w.feed == nil {
		return
	}
	version, err := w.feed.Version()
	if err != nil || (version == w.seen && w.today().String() == w.day) {
		return
	}
	if stamp, err := w.feed.Store.Stamp(); err == nil {
		w.seen, w.day = version, w.today().String()
		w.hub.set(stamp + "." + w.day)
	}
}

func (h *hub) set(stamp string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if stamp == h.stamp {
		return
	}
	h.stamp = stamp
	close(h.changed)
	h.changed = make(chan struct{})
}

// current is the newest stamp.
func (h *hub) current() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stamp
}

// wait answers with the newest stamp once it differs from since, or when the time
// is up or the request ends. Without since it answers at once.
func (h *hub) wait(ctx context.Context, since string, limit time.Duration) string {
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	for {
		h.mu.Lock()
		stamp, changed := h.stamp, h.changed
		h.mu.Unlock()
		if since == "" || stamp != since {
			return stamp
		}
		select {
		case <-changed:
		case <-timeout.C:
			return stamp
		case <-ctx.Done():
			return stamp
		case <-h.stop:
			return stamp
		}
	}
}

func (h *hub) close() {
	h.closed.Do(func() { close(h.stop) })
	<-h.done
}
