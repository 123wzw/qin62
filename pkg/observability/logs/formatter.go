package logs

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/fatih/color"
)

type Formatter interface {
	Format(entry *LogEntry) string
	FormatAll(entries LogEntries) string
}

type TableFormatter struct {
	showHeaders bool
}

func NewTableFormatter() *TableFormatter {
	return &TableFormatter{
		showHeaders: true,
	}
}

func (f *TableFormatter) Format(entry *LogEntry) string {
	return formatTableLine(entry)
}

func (f *TableFormatter) FormatAll(entries LogEntries) string {
	var sb strings.Builder
	tw := tabwriter.NewWriter(&sb, 0, 2, 2, ' ', 0)

	if f.showHeaders {
		fmt.Fprintf(tw, "TIME\tLEVEL\tSOURCE\tSERVICE\tPOD\tMESSAGE\tTRACE ID\n")
		fmt.Fprintf(tw, "----\t-----\t------\t-------\t---\t-------\t--------\n")
	}

	for _, entry := range entries {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			formatTimestamp(entry.Timestamp),
			entry.Level,
			entry.Source,
			entry.Service,
			truncateString(entry.Pod, 20),
			truncateString(entry.Message, 80),
			truncateString(entry.TraceID, 16),
		)
	}

	tw.Flush()
	return sb.String()
}

type JSONFormatter struct {
	Pretty bool
}

func NewJSONFormatter() *JSONFormatter {
	return &JSONFormatter{
		Pretty: true,
	}
}

func (f *JSONFormatter) Format(entry *LogEntry) string {
	if f.Pretty {
		data, _ := json.MarshalIndent(entry, "", "  ")
		return string(data)
	}
	data, _ := json.Marshal(entry)
	return string(data)
}

func (f *JSONFormatter) FormatAll(entries LogEntries) string {
	if f.Pretty {
		data, _ := json.MarshalIndent(entries, "", "  ")
		return string(data)
	}
	data, _ := json.Marshal(entries)
	return string(data)
}

type ColorizedFormatter struct {
	showHeaders bool
}

func NewColorizedFormatter() *ColorizedFormatter {
	return &ColorizedFormatter{
		showHeaders: true,
	}
}

func (f *ColorizedFormatter) Format(entry *LogEntry) string {
	return formatColorizedLine(entry)
}

func (f *ColorizedFormatter) FormatAll(entries LogEntries) string {
	var sb strings.Builder

	if f.showHeaders {
		headerColor := color.New(color.FgWhite, color.Bold).SprintFunc()
		sb.WriteString(headerColor("TIME"))
		sb.WriteString("\t")
		sb.WriteString(headerColor("LEVEL"))
		sb.WriteString("\t")
		sb.WriteString(headerColor("SOURCE"))
		sb.WriteString("\t")
		sb.WriteString(headerColor("SERVICE"))
		sb.WriteString("\t")
		sb.WriteString(headerColor("POD"))
		sb.WriteString("\t")
		sb.WriteString(headerColor("MESSAGE"))
		sb.WriteString("\t")
		sb.WriteString(headerColor("TRACE ID"))
		sb.WriteString("\n")
	}

	for _, entry := range entries {
		sb.WriteString(f.Format(entry))
		sb.WriteString("\n")
	}

	return sb.String()
}

func formatTimestamp(t time.Time) string {
	return t.Format("2006-01-02 15:04:05.000")
}

func formatTableLine(entry *LogEntry) string {
	return fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%s",
		formatTimestamp(entry.Timestamp),
		entry.Level,
		entry.Source,
		entry.Service,
		truncateString(entry.Pod, 20),
		truncateString(entry.Message, 80),
		truncateString(entry.TraceID, 16),
	)
}

func formatColorizedLine(entry *LogEntry) string {
	timestamp := color.New(color.FgHiBlack).SprintFunc()
	traceColor := color.New(color.FgCyan, color.Bold).SprintFunc()
	serviceColor := color.New(color.FgBlue).SprintFunc()
	podColor := color.New(color.FgMagenta).SprintFunc()
	sourceColor := color.New(color.FgYellow).SprintFunc()

	levelStr := strings.ToUpper(string(entry.Level))
	var levelColorFunc func(a ...interface{}) string

	switch entry.Level {
	case LevelError:
		levelColorFunc = color.New(color.FgRed, color.Bold).SprintFunc()
	case LevelWarn:
		levelColorFunc = color.New(color.FgYellow, color.Bold).SprintFunc()
	case LevelInfo:
		levelColorFunc = color.New(color.FgGreen, color.Bold).SprintFunc()
	case LevelDebug:
		levelColorFunc = color.New(color.FgHiBlack, color.Bold).SprintFunc()
	case LevelTrace:
		levelColorFunc = color.New(color.FgBlue, color.Bold).SprintFunc()
	default:
		levelColorFunc = color.New(color.FgWhite).SprintFunc()
	}

	var msgColorFunc func(a ...interface{}) string
	switch entry.Level {
	case LevelError:
		msgColorFunc = color.New(color.FgRed).SprintFunc()
	case LevelWarn:
		msgColorFunc = color.New(color.FgYellow).SprintFunc()
	case LevelInfo:
		msgColorFunc = color.New(color.FgGreen).SprintFunc()
	case LevelTrace:
		msgColorFunc = color.New(color.FgBlue).SprintFunc()
	default:
		msgColorFunc = color.New(color.FgWhite).SprintFunc()
	}

	traceID := entry.TraceID
	if traceID != "" {
		traceID = traceColor(traceID)
	}

	return fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s\t%s",
		timestamp(formatTimestamp(entry.Timestamp)),
		levelColorFunc(levelStr),
		sourceColor(entry.Source),
		serviceColor(entry.Service),
		podColor(truncateString(entry.Pod, 20)),
		msgColorFunc(truncateString(entry.Message, 80)),
		traceID,
	)
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

func NewFormatter(outputFormat string) Formatter {
	switch outputFormat {
	case "json":
		return NewJSONFormatter()
	case "color":
		return NewColorizedFormatter()
	case "table":
		return NewTableFormatter()
	default:
		return NewColorizedFormatter()
	}
}
