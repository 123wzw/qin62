package store

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

type WatchHandler func(event WatchEvent)

type WatcherConfig struct {
	Key             string
	Prefix          bool
	StartRevision   int64
	Handler         WatchHandler
	RetryInterval   time.Duration
	MaxRetries      int
}

type EtcdWatcher struct {
	store     *EtcdStore
	config    *WatcherConfig
	logger    *logrus.Logger
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	eventCh   chan WatchEvent
	mu        sync.RWMutex
	running   bool
	lastRev   int64
}

func NewEtcdWatcher(store *EtcdStore, cfg *WatcherConfig, logger *logrus.Logger) (*EtcdWatcher, error) {
	if store == nil {
		return nil, fmt.Errorf("etcd store is nil")
	}
	if cfg == nil {
		return nil, fmt.Errorf("watcher config is nil")
	}
	if cfg.Handler == nil {
		return nil, fmt.Errorf("watch handler is nil")
	}

	if logger == nil {
		logger = logrus.New()
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &EtcdWatcher{
		store:   store,
		config:  cfg,
		logger:  logger,
		ctx:     ctx,
		cancel:  cancel,
		eventCh: make(chan WatchEvent, 1000),
		lastRev: cfg.StartRevision,
	}, nil
}

func (w *EtcdWatcher) Start() error {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return fmt.Errorf("watcher already running")
	}
	w.running = true
	w.mu.Unlock()

	w.wg.Add(2)
	go w.dispatchEvents()
	go w.watchLoop()

	return nil
}

func (w *EtcdWatcher) Stop() error {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		return nil
	}
	w.running = false
	w.mu.Unlock()

	w.cancel()
	w.wg.Wait()
	close(w.eventCh)

	return nil
}

func (w *EtcdWatcher) watchLoop() {
	defer w.wg.Done()

	retryCount := 0
	retryInterval := w.config.RetryInterval
	if retryInterval == 0 {
		retryInterval = 1 * time.Second
	}

	for {
		select {
		case <-w.ctx.Done():
			w.logger.Info("watcher context done, exiting watch loop")
			return
		default:
		}

		opts := []WatchOption{}
		if w.config.Prefix {
			opts = append(opts, WithWatchPrefix())
		}
		if w.lastRev > 0 {
			opts = append(opts, WithStartRevision(w.lastRev + 1))
		}

		w.logger.Debugf("starting watch on key: %s, prefix: %v, revision: %d",
			w.config.Key, w.config.Prefix, w.lastRev)

		eventCh, err := w.store.Watch(w.ctx, w.config.Key, opts...)
		if err != nil {
			retryCount++
			w.logger.Errorf("watch failed (retry %d/%d): %v", retryCount, w.config.MaxRetries, err)

			if w.config.MaxRetries > 0 && retryCount >= w.config.MaxRetries {
				w.logger.Fatal("max retries reached, exiting watch loop")
				return
			}

			select {
			case <-w.ctx.Done():
				return
			case <-time.After(retryInterval):
				retryInterval *= 2
				if retryInterval > 30*time.Second {
					retryInterval = 30 * time.Second
				}
				continue
			}
		}

		retryCount = 0
		retryInterval = w.config.RetryInterval
		if retryInterval == 0 {
			retryInterval = 1 * time.Second
		}

		for event := range eventCh {
			select {
			case <-w.ctx.Done():
				return
			case w.eventCh <- event:
				if event.KV != nil {
					w.mu.Lock()
					if event.KV.Rev > w.lastRev {
						w.lastRev = event.KV.Rev
					}
					w.mu.Unlock()
				}
			}
		}

		w.logger.Warn("watch channel closed, will reconnect")
	}
}

func (w *EtcdWatcher) dispatchEvents() {
	defer w.wg.Done()

	for {
		select {
		case <-w.ctx.Done():
			w.logger.Info("watcher context done, exiting dispatch loop")
			return
		case event, ok := <-w.eventCh:
			if !ok {
				w.logger.Info("event channel closed, exiting dispatch loop")
				return
			}

			func() {
				defer func() {
					if r := recover(); r != nil {
						w.logger.Errorf("watch handler panic: %v", r)
					}
				}()
				w.config.Handler(event)
			}()
		}
	}
}

func (w *EtcdWatcher) LastRevision() int64 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.lastRev
}

func (w *EtcdWatcher) IsRunning() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.running
}

type MultiWatcher struct {
	store     *EtcdStore
	logger    *logrus.Logger
	watchers  map[string]*EtcdWatcher
	mu        sync.RWMutex
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

func NewMultiWatcher(store *EtcdStore, logger *logrus.Logger) *MultiWatcher {
	ctx, cancel := context.WithCancel(context.Background())
	return &MultiWatcher{
		store:    store,
		logger:   logger,
		watchers: make(map[string]*EtcdWatcher),
		ctx:      ctx,
		cancel:   cancel,
	}
}

func (mw *MultiWatcher) Add(name string, cfg *WatcherConfig) error {
	mw.mu.Lock()
	defer mw.mu.Unlock()

	if _, exists := mw.watchers[name]; exists {
		return fmt.Errorf("watcher %s already exists", name)
	}

	cfgCopy := *cfg
	cfgCtx, cfgCancel := context.WithCancel(mw.ctx)
	_ = cfgCtx
	_ = cfgCancel

	watcher, err := NewEtcdWatcher(mw.store, &cfgCopy, mw.logger)
	if err != nil {
		return fmt.Errorf("create watcher %s failed: %w", name, err)
	}

	if err := watcher.Start(); err != nil {
		return fmt.Errorf("start watcher %s failed: %w", name, err)
	}

	mw.watchers[name] = watcher
	return nil
}

func (mw *MultiWatcher) Remove(name string) error {
	mw.mu.Lock()
	defer mw.mu.Unlock()

	watcher, exists := mw.watchers[name]
	if !exists {
		return fmt.Errorf("watcher %s not found", name)
	}

	if err := watcher.Stop(); err != nil {
		mw.logger.Errorf("stop watcher %s failed: %v", name, err)
	}

	delete(mw.watchers, name)
	return nil
}

func (mw *MultiWatcher) Get(name string) (*EtcdWatcher, bool) {
	mw.mu.RLock()
	defer mw.mu.RUnlock()
	w, ok := mw.watchers[name]
	return w, ok
}

func (mw *MultiWatcher) List() []string {
	mw.mu.RLock()
	defer mw.mu.RUnlock()
	names := make([]string, 0, len(mw.watchers))
	for name := range mw.watchers {
		names = append(names, name)
	}
	return names
}

func (mw *MultiWatcher) StopAll() {
	mw.mu.Lock()
	defer mw.mu.Unlock()

	mw.cancel()

	for name, watcher := range mw.watchers {
		if err := watcher.Stop(); err != nil {
			mw.logger.Errorf("stop watcher %s failed: %v", name, err)
		}
	}

	mw.watchers = make(map[string]*EtcdWatcher)
}
