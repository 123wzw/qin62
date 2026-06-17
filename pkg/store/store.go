package store

import (
	"context"
)

type KV struct {
	Key   string
	Value []byte
	Rev   int64
	Lease int64
}

type EventType int

const (
	EventTypePut EventType = iota
	EventTypeDelete
)

type WatchEvent struct {
	Type   EventType
	KV     *KV
	PrevKV *KV
}

type Store interface {
	Put(ctx context.Context, key string, value []byte, opts ...PutOption) error
	Get(ctx context.Context, key string) (*KV, error)
	List(ctx context.Context, prefix string, opts ...ListOption) ([]*KV, int64, error)
	Delete(ctx context.Context, key string, opts ...DeleteOption) error
	Watch(ctx context.Context, key string, opts ...WatchOption) (<-chan WatchEvent, error)
	Close() error
}

type Transaction interface {
	If(conditions ...Condition) Transaction
	Then(ops ...Op) Transaction
	Else(ops ...Op) Transaction
	Commit(ctx context.Context) (bool, error)
}

type Op struct {
	OpType OpType
	Key    string
	Value  []byte
	Lease  int64
	PrevKV bool
}

type OpType int

const (
	OpPut OpType = iota
	OpGet
	OpDelete
	OpTxn
)

type Condition struct {
	Key         string
	CompareType CompareType
	Target      TargetType
	Value       interface{}
}

type CompareType int

const (
	CompareEqual CompareType = iota
	CompareNotEqual
	CompareGreater
	CompareLess
)

type TargetType int

const (
	TargetVersion TargetType = iota
	TargetCreateRevision
	TargetModRevision
	TargetValue
)

type PutOptions struct {
	Lease int64
	PrevKV bool
	IgnoreLease bool
	IgnoreValue bool
}

type PutOption func(*PutOptions)

func WithLease(lease int64) PutOption {
	return func(o *PutOptions) {
		o.Lease = lease
	}
}

func WithPrevKV() PutOption {
	return func(o *PutOptions) {
		o.PrevKV = true
	}
}

type ListOptions struct {
	Prefix bool
	Limit  int64
	Reverse bool
	FromKey bool
	EndKey  string
}

type ListOption func(*ListOptions)

func WithListPrefix() ListOption {
	return func(o *ListOptions) {
		o.Prefix = true
	}
}

func WithListLimit(limit int64) ListOption {
	return func(o *ListOptions) {
		o.Limit = limit
	}
}

func WithListRange(endKey string) ListOption {
	return func(o *ListOptions) {
		o.EndKey = endKey
	}
}

type DeleteOptions struct {
	Prefix bool
	PrevKV bool
	EndKey string
}

type DeleteOption func(*DeleteOptions)

func WithDeletePrefix() DeleteOption {
	return func(o *DeleteOptions) {
		o.Prefix = true
	}
}

func WithDeletePrevKV() DeleteOption {
	return func(o *DeleteOptions) {
		o.PrevKV = true
	}
}

type WatchOptions struct {
	Prefix bool
	PrevKV bool
	StartRevision int64
	EndKey string
}

type WatchOption func(*WatchOptions)

func WithWatchPrefix() WatchOption {
	return func(o *WatchOptions) {
		o.Prefix = true
	}
}

func WithWatchPrevKV() WatchOption {
	return func(o *WatchOptions) {
		o.PrevKV = true
	}
}

func WithStartRevision(rev int64) WatchOption {
	return func(o *WatchOptions) {
		o.StartRevision = rev
	}
}

func NewPutOp(key string, value []byte, opts ...PutOption) Op {
	options := &PutOptions{}
	for _, opt := range opts {
		opt(options)
	}
	return Op{
		OpType: OpPut,
		Key:    key,
		Value:  value,
		Lease:  options.Lease,
		PrevKV: options.PrevKV,
	}
}

func NewDeleteOp(key string, opts ...DeleteOption) Op {
	options := &DeleteOptions{}
	for _, opt := range opts {
		opt(options)
	}
	return Op{
		OpType: OpDelete,
		Key:    key,
		PrevKV: options.PrevKV,
	}
}

func NewVersionCondition(key string, cmp CompareType, version int64) Condition {
	return Condition{
		Key:         key,
		CompareType: cmp,
		Target:      TargetVersion,
		Value:       version,
	}
}
