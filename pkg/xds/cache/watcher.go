package cache

import (
	"sync"

	"github.com/sirupsen/logrus"
)

type Watcher struct {
	nodeID  string
	events  chan *WatchEvent
	done    chan struct{}
	logger  *logrus.Entry
	mu      sync.Mutex
	closed  bool
	buffer  []*WatchEvent
}

func NewWatcher(nodeID string) *Watcher {
	return &Watcher{
		nodeID: nodeID,
		events: make(chan *WatchEvent, 100),
		done:   make(chan struct{}),
		logger: logrus.WithField("module", "xds-watcher").WithField("node", nodeID),
	}
}

func (w *Watcher) NodeID() string {
	return w.nodeID
}

func (w *Watcher) Events() <-chan *WatchEvent {
	return w.events
}

func (w *Watcher) Send(event *WatchEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		w.logger.Debug("Watcher closed, dropping event")
		return
	}

	select {
	case w.events <- event:
		w.logger.Debugf("Event sent successfully: type=%s, version=%d", event.TypeURL, event.Version)
	default:
		w.logger.Warn("Event channel full, buffering event")
		w.buffer = append(w.buffer, event)

		if len(w.buffer) > 1000 {
			w.logger.Warn("Event buffer overflow, dropping oldest events")
			w.buffer = w.buffer[len(w.buffer)-500:]
		}

		go w.drainBuffer()
	}
}

func (w *Watcher) drainBuffer() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return
	}

	for len(w.buffer) > 0 {
		event := w.buffer[0]
		select {
		case w.events <- event:
			w.buffer = w.buffer[1:]
			w.logger.Debugf("Buffered event sent: type=%s, version=%d", event.TypeURL, event.Version)
		default:
			w.logger.Debug("Channel still full, will retry later")
			return
		}
	}
}

func (w *Watcher) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return
	}

	w.closed = true
	close(w.done)
	close(w.events)
	w.logger.Info("Watcher stopped")
}

func (w *Watcher) IsClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.closed
}

func (w *Watcher) Done() <-chan struct{} {
	return w.done
}

func (w *Watcher) BufferSize() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	return len(w.buffer)
}
