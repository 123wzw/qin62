package logs

import "time"

type LogSource string

const (
	SourceProxy LogSource = "proxy"
	SourceApp   LogSource = "app"
	SourceTrace LogSource = "trace"
	SourceAll   LogSource = "all"
)

type LogLevel string

const (
	LevelDebug LogLevel = "debug"
	LevelInfo  LogLevel = "info"
	LevelWarn  LogLevel = "warn"
	LevelError LogLevel = "error"
	LevelTrace LogLevel = "trace"
)

type LogEntry struct {
	Timestamp time.Time         `json:"timestamp"`
	Level     LogLevel          `json:"level"`
	Service   string            `json:"service"`
	Namespace string            `json:"namespace"`
	Pod       string            `json:"pod"`
	Source    LogSource         `json:"source"`
	Message   string            `json:"message"`
	TraceID   string            `json:"trace_id,omitempty"`
	SpanID    string            `json:"span_id,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

func (e *LogEntry) GetLevelInt() int {
	switch e.Level {
	case LevelTrace:
		return 0
	case LevelDebug:
		return 1
	case LevelInfo:
		return 2
	case LevelWarn:
		return 3
	case LevelError:
		return 4
	default:
		return 2
	}
}

type LogEntries []*LogEntry

func (e LogEntries) Len() int {
	return len(e)
}

func (e LogEntries) Less(i, j int) bool {
	return e[i].Timestamp.Before(e[j].Timestamp)
}

func (e LogEntries) Swap(i, j int) {
	e[i], e[j] = e[j], e[i]
}
