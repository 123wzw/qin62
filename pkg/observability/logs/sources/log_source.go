package sources

import (
	"context"
	"io"

	"github.com/lightmesh/lightmesh/pkg/observability/logs"
)

type LogSource interface {
	Name() string
	Fetch(ctx context.Context, opts FetchOptions) (logs.LogEntries, error)
	Stream(ctx context.Context, opts FetchOptions) (<-chan *logs.LogEntry, error)
}

type FetchOptions struct {
	Service   string
	Namespace string
	Pod       string
	Since     string
	Tail      int
	Follow    bool
	Level     logs.LogLevel
}

type BaseSource struct {
	name string
}

func (b *BaseSource) Name() string {
	return b.name
}

type StreamLogReader interface {
	ReadLogEntry() (*logs.LogEntry, error)
	io.Closer
}
