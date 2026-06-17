package logging

import (
	"context"

	commonlog "github.com/lightmesh/lightmesh/pkg/common/logging"
	"github.com/lightmesh/lightmesh/pkg/telemetry/tracing"
)

type contextKey string

const (
	loggerKey    contextKey = "logger"
	traceIDKey   contextKey = "trace_id"
	spanIDKey    contextKey = "span_id"
	requestIDKey contextKey = "request_id"
	userIDKey    contextKey = "user_id"
)

func WithLogger(ctx context.Context, logger *commonlog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey, logger)
}

func FromContext(ctx context.Context) *commonlog.Logger {
	if logger, ok := ctx.Value(loggerKey).(*commonlog.Logger); ok {
		return logger
	}
	return commonlog.Default()
}

func WithTraceInfo(ctx context.Context) context.Context {
	traceID := tracing.GetTraceID(ctx)
	spanID := tracing.GetSpanID(ctx)

	if traceID != "" {
		ctx = context.WithValue(ctx, traceIDKey, traceID)
	}
	if spanID != "" {
		ctx = context.WithValue(ctx, spanIDKey, spanID)
	}

	return ctx
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDKey, requestID)
}

func WithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, userIDKey, userID)
}

func GetTraceID(ctx context.Context) string {
	if traceID, ok := ctx.Value(traceIDKey).(string); ok {
		return traceID
	}
	return tracing.GetTraceID(ctx)
}

func GetSpanID(ctx context.Context) string {
	if spanID, ok := ctx.Value(spanIDKey).(string); ok {
		return spanID
	}
	return tracing.GetSpanID(ctx)
}

func GetRequestID(ctx context.Context) string {
	if requestID, ok := ctx.Value(requestIDKey).(string); ok {
		return requestID
	}
	return ""
}

func GetUserID(ctx context.Context) string {
	if userID, ok := ctx.Value(userIDKey).(string); ok {
		return userID
	}
	return ""
}

func LoggerFromContext(ctx context.Context) *commonlog.Logger {
	logger := FromContext(ctx)

	fields := commonlog.Fields{}

	if traceID := GetTraceID(ctx); traceID != "" {
		fields["trace_id"] = traceID
	}
	if spanID := GetSpanID(ctx); spanID != "" {
		fields["span_id"] = spanID
	}
	if requestID := GetRequestID(ctx); requestID != "" {
		fields["request_id"] = requestID
	}
	if userID := GetUserID(ctx); userID != "" {
		fields["user_id"] = userID
	}

	if len(fields) > 0 {
		return logger.WithFields(fields)
	}

	return logger
}

func Debug(ctx context.Context, args ...interface{}) {
	LoggerFromContext(ctx).Debug(args...)
}

func Debugf(ctx context.Context, format string, args ...interface{}) {
	LoggerFromContext(ctx).Debugf(format, args...)
}

func Info(ctx context.Context, args ...interface{}) {
	LoggerFromContext(ctx).Info(args...)
}

func Infof(ctx context.Context, format string, args ...interface{}) {
	LoggerFromContext(ctx).Infof(format, args...)
}

func Warn(ctx context.Context, args ...interface{}) {
	LoggerFromContext(ctx).Warn(args...)
}

func Warnf(ctx context.Context, format string, args ...interface{}) {
	LoggerFromContext(ctx).Warnf(format, args...)
}

func Error(ctx context.Context, args ...interface{}) {
	LoggerFromContext(ctx).Error(args...)
}

func Errorf(ctx context.Context, format string, args ...interface{}) {
	LoggerFromContext(ctx).Errorf(format, args...)
}

func Fatal(ctx context.Context, args ...interface{}) {
	LoggerFromContext(ctx).Fatal(args...)
}

func Fatalf(ctx context.Context, format string, args ...interface{}) {
	LoggerFromContext(ctx).Fatalf(format, args...)
}

func WithField(ctx context.Context, key string, value interface{}) context.Context {
	logger := LoggerFromContext(ctx).WithField(key, value)
	return WithLogger(ctx, logger)
}

func WithFields(ctx context.Context, fields commonlog.Fields) context.Context {
	logger := LoggerFromContext(ctx).WithFields(fields)
	return WithLogger(ctx, logger)
}

func WithError(ctx context.Context, err error) context.Context {
	logger := LoggerFromContext(ctx).WithError(err)
	return WithLogger(ctx, logger)
}

func GetContextFields(ctx context.Context) commonlog.Fields {
	fields := commonlog.Fields{}

	if traceID := GetTraceID(ctx); traceID != "" {
		fields["trace_id"] = traceID
	}
	if spanID := GetSpanID(ctx); spanID != "" {
		fields["span_id"] = spanID
	}
	if requestID := GetRequestID(ctx); requestID != "" {
		fields["request_id"] = requestID
	}
	if userID := GetUserID(ctx); userID != "" {
		fields["user_id"] = userID
	}

	return fields
}
