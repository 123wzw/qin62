package store

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	etcd "go.etcd.io/etcd/client/v3"
	"github.com/sirupsen/logrus"
)

type EtcdConfig struct {
	Endpoints   []string
	DialTimeout time.Duration
	Username    string
	Password    string
	TLSConfig   *TLSConfig
	MaxRetries  int
	AutoSync    bool
	AutoSyncInterval time.Duration
}

type TLSConfig struct {
	Enabled    bool
	CertFile   string
	KeyFile    string
	CACertFile string
	Insecure   bool
}

type EtcdStore struct {
	client *etcd.Client
	config *EtcdConfig
	logger *logrus.Logger
	mu     sync.RWMutex
	connCtx context.Context
	connCancel context.CancelFunc
	leaseMap map[int64]*leaseEntry
	wg sync.WaitGroup
}

type leaseEntry struct {
	leaseID etcd.LeaseID
	ttl     time.Duration
	keepAliveCh <-chan *etcd.LeaseKeepAliveResponse
	ctx     context.Context
	cancel  context.CancelFunc
}

func NewEtcdStore(cfg *EtcdConfig, logger *logrus.Logger) (*EtcdStore, error) {
	if cfg == nil {
		return nil, fmt.Errorf("etcd config is nil")
	}
	if len(cfg.Endpoints) == 0 {
		return nil, fmt.Errorf("etcd endpoints is empty")
	}

	if logger == nil {
		logger = logrus.New()
	}

	etcdCfg := etcd.Config{
		Endpoints:        cfg.Endpoints,
		DialTimeout:      cfg.DialTimeout,
		Username:         cfg.Username,
		Password:         cfg.Password,
		AutoSyncInterval: cfg.AutoSyncInterval,
	}

	if cfg.TLSConfig != nil && cfg.TLSConfig.Enabled {
		tlsCfg, err := buildTLSConfig(cfg.TLSConfig)
		if err != nil {
			return nil, fmt.Errorf("build tls config failed: %w", err)
		}
		etcdCfg.TLS = tlsCfg
	}

	client, err := etcd.New(etcdCfg)
	if err != nil {
		return nil, fmt.Errorf("create etcd client failed: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	store := &EtcdStore{
		client:     client,
		config:     cfg,
		logger:     logger,
		connCtx:    ctx,
		connCancel: cancel,
		leaseMap:   make(map[int64]*leaseEntry),
	}

	if cfg.AutoSync {
		store.wg.Add(1)
		go store.autoSyncMembers()
	}

	return store, nil
}

func buildTLSConfig(cfg *TLSConfig) (*tls.Config, error) {
	tlsCfg := &tls.Config{
		InsecureSkipVerify: cfg.Insecure,
	}

	if cfg.CACertFile != "" {
		caCert, err := os.ReadFile(cfg.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("read ca cert failed: %w", err)
		}
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("append ca cert failed")
		}
		tlsCfg.RootCAs = caCertPool
	}

	if cfg.CertFile != "" && cfg.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load x509 key pair failed: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}

	return tlsCfg, nil
}

func (s *EtcdStore) Put(ctx context.Context, key string, value []byte, opts ...PutOption) error {
	options := &PutOptions{}
	for _, opt := range opts {
		opt(options)
	}

	etcdOpts := []etcd.OpOption{}
	if options.Lease > 0 {
		etcdOpts = append(etcdOpts, etcd.WithLease(etcd.LeaseID(options.Lease)))
	}
	if options.PrevKV {
		etcdOpts = append(etcdOpts, etcd.WithPrevKV())
	}
	if options.IgnoreLease {
		etcdOpts = append(etcdOpts, etcd.WithIgnoreLease())
	}
	if options.IgnoreValue {
		etcdOpts = append(etcdOpts, etcd.WithIgnoreValue())
	}

	operation := func() error {
		_, err := s.client.Put(ctx, key, string(value), etcdOpts...)
		if err != nil {
			if isRetryableError(err) {
				return err
			}
			return backoff.Permanent(err)
		}
		return nil
	}

	backoffCfg := backoff.WithMaxRetries(backoff.NewExponentialBackOff(), uint64(s.config.MaxRetries))
	return backoff.Retry(operation, backoff.WithContext(backoffCfg, ctx))
}

func (s *EtcdStore) Get(ctx context.Context, key string) (*KV, error) {
	var resp *etcd.GetResponse
	var err error

	operation := func() error {
		resp, err = s.client.Get(ctx, key)
		if err != nil {
			if isRetryableError(err) {
				return err
			}
			return backoff.Permanent(err)
		}
		return nil
	}

	backoffCfg := backoff.WithMaxRetries(backoff.NewExponentialBackOff(), uint64(s.config.MaxRetries))
	if err := backoff.Retry(operation, backoff.WithContext(backoffCfg, ctx)); err != nil {
		return nil, fmt.Errorf("get key failed: %w", err)
	}

	if len(resp.Kvs) == 0 {
		return nil, nil
	}

	kv := resp.Kvs[0]
	return &KV{
		Key:   string(kv.Key),
		Value: kv.Value,
		Rev:   kv.ModRevision,
		Lease: int64(kv.Lease),
	}, nil
}

func (s *EtcdStore) List(ctx context.Context, prefix string, opts ...ListOption) ([]*KV, int64, error) {
	options := &ListOptions{}
	for _, opt := range opts {
		opt(options)
	}

	etcdOpts := []etcd.OpOption{}
	if options.Prefix {
		etcdOpts = append(etcdOpts, etcd.WithPrefix())
	}
	if options.Limit > 0 {
		etcdOpts = append(etcdOpts, etcd.WithLimit(options.Limit))
	}
	if options.Reverse {
		etcdOpts = append(etcdOpts, etcd.WithSort(etcd.SortByKey, etcd.SortDescend))
	}
	if options.EndKey != "" {
		etcdOpts = append(etcdOpts, etcd.WithRange(options.EndKey))
	}
	if options.FromKey {
		etcdOpts = append(etcdOpts, etcd.WithFromKey())
	}

	var resp *etcd.GetResponse
	var err error

	operation := func() error {
		resp, err = s.client.Get(ctx, prefix, etcdOpts...)
		if err != nil {
			if isRetryableError(err) {
				return err
			}
			return backoff.Permanent(err)
		}
		return nil
	}

	backoffCfg := backoff.WithMaxRetries(backoff.NewExponentialBackOff(), uint64(s.config.MaxRetries))
	if err := backoff.Retry(operation, backoff.WithContext(backoffCfg, ctx)); err != nil {
		return nil, 0, fmt.Errorf("list keys failed: %w", err)
	}

	kvs := make([]*KV, 0, len(resp.Kvs))
	for _, kv := range resp.Kvs {
		kvs = append(kvs, &KV{
			Key:   string(kv.Key),
			Value: kv.Value,
			Rev:   kv.ModRevision,
			Lease: int64(kv.Lease),
		})
	}

	return kvs, resp.Header.Revision, nil
}

func (s *EtcdStore) Delete(ctx context.Context, key string, opts ...DeleteOption) error {
	options := &DeleteOptions{}
	for _, opt := range opts {
		opt(options)
	}

	etcdOpts := []etcd.OpOption{}
	if options.Prefix {
		etcdOpts = append(etcdOpts, etcd.WithPrefix())
	}
	if options.PrevKV {
		etcdOpts = append(etcdOpts, etcd.WithPrevKV())
	}
	if options.EndKey != "" {
		etcdOpts = append(etcdOpts, etcd.WithRange(options.EndKey))
	}

	operation := func() error {
		_, err := s.client.Delete(ctx, key, etcdOpts...)
		if err != nil {
			if isRetryableError(err) {
				return err
			}
			return backoff.Permanent(err)
		}
		return nil
	}

	backoffCfg := backoff.WithMaxRetries(backoff.NewExponentialBackOff(), uint64(s.config.MaxRetries))
	return backoff.Retry(operation, backoff.WithContext(backoffCfg, ctx))
}

func (s *EtcdStore) Watch(ctx context.Context, key string, opts ...WatchOption) (<-chan WatchEvent, error) {
	options := &WatchOptions{}
	for _, opt := range opts {
		opt(options)
	}

	etcdOpts := []etcd.OpOption{}
	if options.Prefix {
		etcdOpts = append(etcdOpts, etcd.WithPrefix())
	}
	if options.PrevKV {
		etcdOpts = append(etcdOpts, etcd.WithPrevKV())
	}
	if options.StartRevision > 0 {
		etcdOpts = append(etcdOpts, etcd.WithRev(options.StartRevision))
	}
	if options.EndKey != "" {
		etcdOpts = append(etcdOpts, etcd.WithRange(options.EndKey))
	}

	eventCh := make(chan WatchEvent, 100)

	go func() {
		defer close(eventCh)

		watchCh := s.client.Watch(ctx, key, etcdOpts...)
		for {
			select {
			case <-ctx.Done():
				return
			case resp, ok := <-watchCh:
				if !ok {
					return
				}
				if resp.Err() != nil {
					s.logger.Errorf("watch error: %v", resp.Err())
					return
				}
				for _, event := range resp.Events {
					we := WatchEvent{}
					switch event.Type {
					case etcd.EventTypePut:
						we.Type = EventTypePut
					case etcd.EventTypeDelete:
						we.Type = EventTypeDelete
					}
					if event.Kv != nil {
						we.KV = &KV{
							Key:   string(event.Kv.Key),
							Value: event.Kv.Value,
							Rev:   event.Kv.ModRevision,
							Lease: int64(event.Kv.Lease),
						}
					}
					if event.PrevKv != nil {
						we.PrevKV = &KV{
							Key:   string(event.PrevKv.Key),
							Value: event.PrevKv.Value,
							Rev:   event.PrevKv.ModRevision,
							Lease: int64(event.PrevKv.Lease),
						}
					}
					select {
					case eventCh <- we:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()

	return eventCh, nil
}

func (s *EtcdStore) Txn(ctx context.Context) Transaction {
	return &etcdTransaction{
		store: s,
		txn:   s.client.Txn(ctx),
		ctx:   ctx,
	}
}

func (s *EtcdStore) GrantLease(ctx context.Context, ttl time.Duration) (int64, error) {
	resp, err := s.client.Grant(ctx, int64(ttl.Seconds()))
	if err != nil {
		return 0, fmt.Errorf("grant lease failed: %w", err)
	}

	leaseID := int64(resp.ID)

	keepAliveCh, err := s.client.KeepAlive(ctx, resp.ID)
	if err != nil {
		s.client.Revoke(ctx, resp.ID)
		return 0, fmt.Errorf("keep alive failed: %w", err)
	}

	leaseCtx, leaseCancel := context.WithCancel(s.connCtx)

	s.mu.Lock()
	s.leaseMap[leaseID] = &leaseEntry{
		leaseID:     resp.ID,
		ttl:         ttl,
		keepAliveCh: keepAliveCh,
		ctx:         leaseCtx,
		cancel:      leaseCancel,
	}
	s.mu.Unlock()

	go s.keepLeaseAlive(leaseID, keepAliveCh, leaseCtx)

	return leaseID, nil
}

func (s *EtcdStore) RevokeLease(ctx context.Context, leaseID int64) error {
	s.mu.Lock()
	entry, ok := s.leaseMap[leaseID]
	if ok {
		entry.cancel()
		delete(s.leaseMap, leaseID)
	}
	s.mu.Unlock()

	_, err := s.client.Revoke(ctx, etcd.LeaseID(leaseID))
	if err != nil {
		return fmt.Errorf("revoke lease failed: %w", err)
	}
	return nil
}

func (s *EtcdStore) keepLeaseAlive(leaseID int64, ch <-chan *etcd.LeaseKeepAliveResponse, ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case resp, ok := <-ch:
			if !ok {
				s.logger.Warnf("lease keepalive channel closed for lease %d", leaseID)
				return
			}
			if resp == nil {
				s.logger.Warnf("lease keepalive response is nil for lease %d", leaseID)
				return
			}
		}
	}
}

func (s *EtcdStore) autoSyncMembers() {
	defer s.wg.Done()

	ticker := time.NewTicker(s.config.AutoSyncInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.connCtx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.connCtx, 5*time.Second)
			err := s.client.Sync(ctx)
			cancel()
			if err != nil {
				s.logger.Errorf("sync etcd members failed: %v", err)
			} else {
				s.logger.Debug("synced etcd members successfully")
			}
		}
	}
}

func (s *EtcdStore) Close() error {
	s.connCancel()

	s.mu.Lock()
	for _, entry := range s.leaseMap {
		entry.cancel()
	}
	s.leaseMap = make(map[int64]*leaseEntry)
	s.mu.Unlock()

	s.wg.Wait()

	if s.client != nil {
		return s.client.Close()
	}
	return nil
}

func (s *EtcdStore) Client() *etcd.Client {
	return s.client
}

type etcdTransaction struct {
	store *EtcdStore
	txn   etcd.Txn
	ctx   context.Context
	conds []etcd.Cmp
	thens []etcd.Op
	elses []etcd.Op
}

func (t *etcdTransaction) If(conditions ...Condition) Transaction {
	for _, cond := range conditions {
		cmp := t.convertCondition(cond)
		t.conds = append(t.conds, cmp)
	}
	return t
}

func (t *etcdTransaction) Then(ops ...Op) Transaction {
	for _, op := range ops {
		etcdOp := t.convertOp(op)
		t.thens = append(t.thens, etcdOp)
	}
	return t
}

func (t *etcdTransaction) Else(ops ...Op) Transaction {
	for _, op := range ops {
		etcdOp := t.convertOp(op)
		t.elses = append(t.elses, etcdOp)
	}
	return t
}

func (t *etcdTransaction) Commit(ctx context.Context) (bool, error) {
	resp, err := t.txn.If(t.conds...).Then(t.thens...).Else(t.elses...).Commit()
	if err != nil {
		return false, fmt.Errorf("commit transaction failed: %w", err)
	}
	return resp.Succeeded, nil
}

func (t *etcdTransaction) convertCondition(cond Condition) etcd.Cmp {
	var target string
	switch cond.Target {
	case TargetVersion:
		target = "Version"
	case TargetCreateRevision:
		target = "CreateRevision"
	case TargetModRevision:
		target = "ModRevision"
	case TargetValue:
		target = "Value"
	}

	var cmp etcd.Cmp
	switch cond.CompareType {
	case CompareEqual:
		cmp = etcd.Compare(etcd.Key(cond.Key), target, cond.Value)
	case CompareNotEqual:
		cmp = etcd.Compare(etcd.Key(cond.Key), target, "!=", cond.Value)
	case CompareGreater:
		cmp = etcd.Compare(etcd.Key(cond.Key), target, ">", cond.Value)
	case CompareLess:
		cmp = etcd.Compare(etcd.Key(cond.Key), target, "<", cond.Value)
	}
	return cmp
}

func (t *etcdTransaction) convertOp(op Op) etcd.Op {
	switch op.OpType {
	case OpPut:
		opts := []etcd.OpOption{}
		if op.Lease > 0 {
			opts = append(opts, etcd.WithLease(etcd.LeaseID(op.Lease)))
		}
		if op.PrevKV {
			opts = append(opts, etcd.WithPrevKV())
		}
		return etcd.OpPut(op.Key, string(op.Value), opts...)
	case OpDelete:
		opts := []etcd.OpOption{}
		if op.PrevKV {
			opts = append(opts, etcd.WithPrevKV())
		}
		return etcd.OpDelete(op.Key, opts...)
	case OpGet:
		return etcd.OpGet(op.Key)
	default:
		return etcd.Op{}
	}
}

func isRetryableError(err error) bool {
	switch err {
	case rpctypes.ErrUnavailable,
		rpctypes.ErrTimeout,
		rpctypes.ErrTooManyRequests,
		rpctypes.ErrNoSpace,
		rpctypes.ErrTemporary:
		return true
	}
	return false
}
