package testutils

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"
)

func GetFreePort() (int, error) {
	addr, err := net.ResolveTCPAddr("tcp", "localhost:0")
	if err != nil {
		return 0, err
	}

	l, err := net.ListenTCP("tcp", addr)
	if err != nil {
		return 0, err
	}
	defer l.Close()

	return l.Addr().(*net.TCPAddr).Port, nil
}

func WaitForPort(ctx context.Context, host string, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 100*time.Millisecond)
			if err == nil {
				conn.Close()
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return fmt.Errorf("timeout waiting for port %d on %s", port, host)
}

func WaitForHTTP(ctx context.Context, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{
		Timeout: 500 * time.Millisecond,
	}

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			resp, err := client.Get(url)
			if err == nil {
				resp.Body.Close()
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return fmt.Errorf("timeout waiting for HTTP endpoint %s", url)
}

func StartTestServer(handler http.Handler) (*httptest.Server, string, int) {
	server := httptest.NewServer(handler)
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	p := 0
	fmt.Sscanf(port, "%d", &p)
	return server, host, p
}

func StartTestServerTLS(handler http.Handler) (*httptest.Server, string, int) {
	server := httptest.NewTLSServer(handler)
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "https://"))
	p := 0
	fmt.Sscanf(port, "%d", &p)
	return server, host, p
}

func CreateTempFile(content string) (string, func(), error) {
	tmpfile, err := os.CreateTemp("", "test-*")
	if err != nil {
		return "", nil, err
	}

	if _, err := tmpfile.Write([]byte(content)); err != nil {
		tmpfile.Close()
		os.Remove(tmpfile.Name())
		return "", nil, err
	}
	tmpfile.Close()

	cleanup := func() {
		os.Remove(tmpfile.Name())
	}

	return tmpfile.Name(), cleanup, nil
}

func Retry(ctx context.Context, fn func() error, maxAttempts int, interval time.Duration) error {
	var err error
	for i := 0; i < maxAttempts; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			err = fn()
			if err == nil {
				return nil
			}
			time.Sleep(interval)
		}
	}
	return fmt.Errorf("failed after %d attempts: %w", maxAttempts, err)
}

func AssertEventually(t TestingT, condition func() bool, timeout time.Duration, interval time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(interval)
	}
	return false
}

type TestingT interface {
	Errorf(format string, args ...interface{})
	Fatalf(format string, args ...interface{})
}

func ChanToString(ch <-chan struct{}, timeout time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(timeout):
		return false
	}
}

func MapContains[K comparable, V any](m map[K]V, keys ...K) bool {
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

func Contains[T comparable](slice []T, items ...T) bool {
	for _, item := range items {
		found := false
		for _, s := range slice {
			if s == item {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func Ptr[T any](v T) *T {
	return &v
}

func Must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
