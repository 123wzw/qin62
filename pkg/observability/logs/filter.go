package logs

import (
	"strings"
	"time"
)

type Filter struct {
	TraceID   string
	Level     LogLevel
	Keyword   string
	Service   string
	Namespace string
	Since     time.Time
	Until     time.Time
	Source    LogSource
}

func (f *Filter) Match(entry *LogEntry) bool {
	if f.TraceID != "" {
		if entry.TraceID != f.TraceID {
			return false
		}
	}

	if f.Level != "" {
		if entry.GetLevelInt() < levelToInt(f.Level) {
			return false
		}
	}

	if f.Keyword != "" {
		if !strings.Contains(strings.ToLower(entry.Message), strings.ToLower(f.Keyword)) {
			return false
		}
	}

	if f.Service != "" {
		if entry.Service != f.Service {
			return false
		}
	}

	if f.Namespace != "" {
		if entry.Namespace != f.Namespace {
			return false
		}
	}

	if !f.Since.IsZero() {
		if entry.Timestamp.Before(f.Since) {
			return false
		}
	}

	if !f.Until.IsZero() {
		if entry.Timestamp.After(f.Until) {
			return false
		}
	}

	if f.Source != "" && f.Source != SourceAll {
		if entry.Source != f.Source {
			return false
		}
	}

	return true
}

func (f *Filter) Apply(entries LogEntries) LogEntries {
	var filtered LogEntries
	for _, entry := range entries {
		if f.Match(entry) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func (f *Filter) FilterStream(input <-chan *LogEntry) <-chan *LogEntry {
	output := make(chan *LogEntry, 100)

	go func() {
		defer close(output)
		for entry := range input {
			if f.Match(entry) {
				output <- entry
			}
		}
	}()

	return output
}

func levelToInt(level LogLevel) int {
	switch level {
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

func NewFilter() *Filter {
	return &Filter{}
}

func (f *Filter) WithTraceID(traceID string) *Filter {
	f.TraceID = traceID
	return f
}

func (f *Filter) WithLevel(level LogLevel) *Filter {
	f.Level = level
	return f
}

func (f *Filter) WithKeyword(keyword string) *Filter {
	f.Keyword = keyword
	return f
}

func (f *Filter) WithService(service string) *Filter {
	f.Service = service
	return f
}

func (f *Filter) WithNamespace(namespace string) *Filter {
	f.Namespace = namespace
	return f
}

func (f *Filter) WithSince(since time.Time) *Filter {
	f.Since = since
	return f
}

func (f *Filter) WithUntil(until time.Time) *Filter {
	f.Until = until
	return f
}

func (f *Filter) WithSource(source LogSource) *Filter {
	f.Source = source
	return f
}
