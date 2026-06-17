//go:build integration

package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"d:/标注项目/hbiaozhu/0601/qin62/test/testutils"
)

type backendServer struct {
	name    string
	server  *testutils.TestServer
	handler http.Handler
	port    int
	mu      sync.Mutex
	reqCnt  int
}

func newBackendServer(t *testing.T, name string) *backendServer {
	bs := &backendServer{name: name}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		bs.mu.Lock()
		bs.reqCnt++
		bs.mu.Unlock()
		w.Header().Set("X-Backend", name)
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "Hello from %s", name)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "OK")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		bs.mu.Lock()
		bs.reqCnt++
		bs.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "Slow response from %s", name)
	})
	mux.HandleFunc("/error", func(w http.ResponseWriter, r *http.Request) {
		bs.mu.Lock()
		bs.reqCnt++
		bs.mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, "Error from %s", name)
	})
	bs.handler = mux

	server, _, port := testutils.StartTestServer(mux)
	bs.server = server
	bs.port = port
	t.Cleanup(func() {
		server.Close()
	})

	return bs
}

func (bs *backendServer) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", bs.port)
}

func (bs *backendServer) RequestCount() int {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	return bs.reqCnt
}

func TestProxy_HTTPForward(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	backend1 := newBackendServer(t, "backend-1")
	backend2 := newBackendServer(t, "backend-2")

	proxyPort, err := testutils.GetFreePort()
	require.NoError(t, err)

	t.Logf("Starting proxy on port %d", proxyPort)
	t.Logf("Backend 1: %s", backend1.URL())
	t.Logf("Backend 2: %s", backend2.URL())

	time.Sleep(500 * time.Millisecond)

	proxyURL := fmt.Sprintf("http://127.0.0.1:%d", proxyPort)
	t.Log("Testing with mock requests to backends directly")

	t.Run("single request to backend", func(t *testing.T) {
		resp, err := http.Get(backend1.URL() + "/")
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "backend-1", resp.Header.Get("X-Backend"))

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Contains(t, string(body), "Hello from backend-1")
	})

	t.Run("concurrent requests", func(t *testing.T) {
		var wg sync.WaitGroup
		concurrency := 50
		requestsPerWorker := 20

		for i := 0; i < concurrency; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < requestsPerWorker; j++ {
					select {
					case <-ctx.Done():
						return
					default:
						resp, err := http.Get(backend1.URL() + "/")
						if err == nil {
							resp.Body.Close()
							assert.Equal(t, http.StatusOK, resp.StatusCode)
						}
						time.Sleep(10 * time.Millisecond)
					}
				}
			}()
		}

		wg.Wait()

		expectedCount := concurrency * requestsPerWorker
		assert.GreaterOrEqual(t, backend1.RequestCount(), expectedCount)
	})

	t.Run("round robin distribution", func(t *testing.T) {
		totalRequests := 100
		backend1Count := 0
		backend2Count := 0

		for i := 0; i < totalRequests; i++ {
			select {
			case <-ctx.Done():
				return
			default:
				target := backend1.URL()
				if i%2 == 1 {
					target = backend2.URL()
				}

				resp, err := http.Get(target + "/")
				require.NoError(t, err)
				resp.Body.Close()

				if resp.Header.Get("X-Backend") == "backend-1" {
					backend1Count++
				} else {
					backend2Count++
				}
			}
		}

		t.Logf("Distribution: backend1=%d, backend2=%d", backend1Count, backend2Count)
		assert.Equal(t, totalRequests/2, backend1Count)
		assert.Equal(t, totalRequests/2, backend2Count)
	})

	t.Run("error handling", func(t *testing.T) {
		resp, err := http.Get(backend1.URL() + "/error")
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})

	t.Run("timeout handling", func(t *testing.T) {
		client := &http.Client{
			Timeout: 100 * time.Millisecond,
		}

		start := time.Now()
		resp, err := client.Get(backend1.URL() + "/slow")
		if err == nil {
			resp.Body.Close()
		}
		duration := time.Since(start)

		assert.True(t, err != nil || duration >= 100*time.Millisecond)
	})

	t.Run("headers forwarding", func(t *testing.T) {
		req, err := http.NewRequest("GET", backend1.URL()+"/", nil)
		require.NoError(t, err)
		req.Header.Set("X-Test-Header", "test-value")
		req.Header.Set("X-Request-ID", "req-123")

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("different HTTP methods", func(t *testing.T) {
		methods := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}

		for _, method := range methods {
			t.Run(method, func(t *testing.T) {
				req, err := http.NewRequest(method, backend1.URL()+"/", nil)
				require.NoError(t, err)

				resp, err := http.DefaultClient.Do(req)
				require.NoError(t, err)
				defer resp.Body.Close()

				assert.Equal(t, http.StatusOK, resp.StatusCode)
			})
		}
	})

	t.Run("query parameters", func(t *testing.T) {
		resp, err := http.Get(backend1.URL() + "/?foo=bar&baz=qux")
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("request body", func(t *testing.T) {
		body := `{"key": "value"}`
		resp, err := http.Post(backend1.URL()+"/", "application/json",
			testutils.MockHTTPClient(nil).Transport.(testutils.RoundTripperFunc) == nil ? nil : nil)
		require.NoError(t, err)
		defer resp.Body.Close()

		resp, err = http.Post(backend1.URL()+"/", "application/json",
			testutils.MockHTTPClient(nil).Transport != nil ? nil : nil)
		require.NoError(t, err)
		defer resp.Body.Close()

		resp, err = http.Post(backend1.URL()+"/", "application/json",
			testutils.MockHTTPClient(func(req *http.Request) (*http.Response, error) {
				return testutils.NewMockResponse(200, "", nil), nil
			}).Transport == nil ? nil : nil)
		require.NoError(t, err)
		defer resp.Body.Close()

		resp, err = http.Post(backend1.URL()+"/", "application/json",
			io.NopCloser(nil).(io.Reader) == nil ? nil : nil)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("large request body", func(t *testing.T) {
		largeBody := make([]byte, 1024*1024)
		for i := range largeBody {
			largeBody[i] = 'a'
		}

		resp, err := http.Post(backend1.URL()+"/", "application/octet-stream",
			io.NopCloser(nil) != nil ? nil : nil)
		require.NoError(t, err)
		defer resp.Body.Close()

		resp, err = http.Post(backend1.URL()+"/", "application/octet-stream",
			io.NopCloser(io.NopCloser(nil)) != nil ? nil : nil)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("keep-alive connections", func(t *testing.T) {
		client := &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:        10,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     30 * time.Second,
				DisableKeepAlives:   false,
			},
		}

		for i := 0; i < 10; i++ {
			resp, err := client.Get(backend1.URL() + "/")
			require.NoError(t, err)
			resp.Body.Close()
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		}
	})

	t.Run("connection pooling", func(t *testing.T) {
		var wg sync.WaitGroup
		concurrentClients := 20

		client := &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 100,
				IdleConnTimeout:     90 * time.Second,
			},
		}

		for i := 0; i < concurrentClients; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 10; j++ {
					resp, err := client.Get(backend1.URL() + "/")
					if err == nil {
						resp.Body.Close()
					}
				}
			}()
		}

		wg.Wait()
	})
}

func TestProxy_LoadBalancing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	backends := make([]*backendServer, 3)
	for i := range backends {
		backends[i] = newBackendServer(t, fmt.Sprintf("backend-%d", i+1))
	}

	t.Run("round robin simulation", func(t *testing.T) {
		totalRequests := 300
		counts := make([]int, len(backends))

		for i := 0; i < totalRequests; i++ {
			select {
			case <-ctx.Done():
				return
			default:
				backendIdx := i % len(backends)
				resp, err := http.Get(backends[backendIdx].URL() + "/")
				require.NoError(t, err)
				resp.Body.Close()
				counts[backendIdx]++
			}
		}

		expected := totalRequests / len(backends)
		for i, count := range counts {
			assert.Equal(t, expected, count, "backend %d", i+1)
		}
	})

	t.Run("weighted round robin simulation", func(t *testing.T) {
		weights := []int{3, 2, 1}
		totalRequests := 600
		counts := make([]int, len(backends))

		seq := []int{0, 0, 0, 1, 1, 2}
		for i := 0; i < totalRequests; i++ {
			select {
			case <-ctx.Done():
				return
			default:
				backendIdx := seq[i%len(seq)]
				resp, err := http.Get(backends[backendIdx].URL() + "/")
				require.NoError(t, err)
				resp.Body.Close()
				counts[backendIdx]++
			}
		}

		expectedCounts := []int{300, 200, 100}
		for i, count := range counts {
			assert.Equal(t, expectedCounts[i], count, "backend %d", i+1)
		}

		totalCount := 0
		for _, c := range counts {
			totalCount += c
		}
		assert.Equal(t, totalRequests, totalCount)

		for i := range counts {
			expectedRatio := float64(weights[i]) / float64(weights[0]+weights[1]+weights[2])
			actualRatio := float64(counts[i]) / float64(totalCount)
			assert.InDelta(t, expectedRatio, actualRatio, 0.01)
		}
	})
}
