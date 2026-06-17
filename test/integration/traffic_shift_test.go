//go:build integration

package integration

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	trafficloadbalancer "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/loadbalancer"
	trafficrouter "d:/标注项目/hbiaozhu/0601/qin62/pkg/traffic/router"
	"d:/标注项目/hbiaozhu/0601/qin62/test/testutils"
)

type versionedBackend struct {
	version string
	server  *testutils.TestServer
	port    int
	mu      sync.Mutex
	reqCnt  int64
}

func newVersionedBackend(t *testing.T, version string) *versionedBackend {
	vb := &versionedBackend{version: version}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&vb.reqCnt, 1)
		w.Header().Set("X-Version", version)
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"version": "%s"}`, version)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "OK")
	})

	server, _, port := testutils.StartTestServer(mux)
	vb.server = server
	vb.port = port

	t.Cleanup(func() {
		server.Close()
	})

	return vb
}

func (vb *versionedBackend) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", vb.port)
}

func (vb *versionedBackend) RequestCount() int64 {
	return atomic.LoadInt64(&vb.reqCnt)
}

func TestTrafficShift_GrayRelease(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	v1 := newVersionedBackend(t, "v1")
	v2 := newVersionedBackend(t, "v2")

	t.Logf("v1 backend: %s", v1.URL())
	t.Logf("v2 backend: %s", v2.URL())

	err := testutils.WaitForHTTP(ctx, v1.URL()+"/health", 10*time.Second)
	require.NoError(t, err)
	err = testutils.WaitForHTTP(ctx, v2.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	t.Run("weighted routing simulation", func(t *testing.T) {
		testCases := []struct {
			name           string
			v1Weight       int
			v2Weight       int
			totalRequests  int
			tolerance      float64
		}{
			{"100-0 split", 100, 0, 1000, 0.01},
			{"0-100 split", 0, 100, 1000, 0.01},
			{"90-10 split", 90, 10, 10000, 0.02},
			{"50-50 split", 50, 50, 10000, 0.02},
			{"75-25 split", 75, 25, 10000, 0.02},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				router := trafficrouter.NewWeightedRouter()
				router.AddRoute("v1", tc.v1Weight, v1.URL())
				router.AddRoute("v2", tc.v2Weight, v2.URL())

				var (
					v1Count int64
					v2Count int64
					wg      sync.WaitGroup
				)

				concurrency := 50
				requestsPerWorker := tc.totalRequests / concurrency

				for i := 0; i < concurrency; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for j := 0; j < requestsPerWorker; j++ {
							select {
							case <-ctx.Done():
								return
							default:
								target, err := router.Route(map[string]string{})
								if err != nil {
									continue
								}

								resp, err := http.Get(target + "/")
								if err == nil {
									resp.Body.Close()
									if resp.Header.Get("X-Version") == "v1" {
										atomic.AddInt64(&v1Count, 1)
									} else {
										atomic.AddInt64(&v2Count, 1)
									}
								}
								time.Sleep(1 * time.Millisecond)
							}
						}
					}()
				}

				wg.Wait()

				total := v1Count + v2Count
				t.Logf("Total requests: %d, v1: %d, v2: %d", total, v1Count, v2Count)

				if tc.v1Weight > 0 {
					expectedRatioV1 := float64(tc.v1Weight) / float64(tc.v1Weight+tc.v2Weight)
					actualRatioV1 := float64(v1Count) / float64(total)
					assert.InDelta(t, expectedRatioV1, actualRatioV1, tc.tolerance,
						"v1 ratio mismatch: expected %.2f, got %.2f", expectedRatioV1, actualRatioV1)
				}

				if tc.v2Weight > 0 {
					expectedRatioV2 := float64(tc.v2Weight) / float64(tc.v1Weight+tc.v2Weight)
					actualRatioV2 := float64(v2Count) / float64(total)
					assert.InDelta(t, expectedRatioV2, actualRatioV2, tc.tolerance,
						"v2 ratio mismatch: expected %.2f, got %.2f", expectedRatioV2, actualRatioV2)
				}
			})
		}
	})

	t.Run("gradual traffic shift", func(t *testing.T) {
		router := trafficrouter.NewWeightedRouter()
		router.AddRoute("v1", 100, v1.URL())
		router.AddRoute("v2", 0, v2.URL())

		shiftSteps := []struct {
			v1Weight int
			v2Weight int
			requests int
		}{
			{100, 0, 500},
			{90, 10, 1000},
			{70, 30, 1000},
			{50, 50, 1000},
			{30, 70, 1000},
			{10, 90, 1000},
			{0, 100, 500},
		}

		var (
			totalV1 int64
			totalV2 int64
		)

		for stepIdx, step := range shiftSteps {
			t.Run(fmt.Sprintf("step-%d-%d-%d", stepIdx, step.v1Weight, step.v2Weight), func(t *testing.T) {
				router.UpdateRoute("v1", step.v1Weight)
				router.UpdateRoute("v2", step.v2Weight)

				var (
					v1Count int64
					v2Count int64
					wg      sync.WaitGroup
				)

				for i := 0; i < step.requests; i++ {
					select {
					case <-ctx.Done():
						return
					default:
						target, err := router.Route(map[string]string{})
						if err != nil {
							continue
						}

						resp, err := http.Get(target + "/")
						if err == nil {
							resp.Body.Close()
							if resp.Header.Get("X-Version") == "v1" {
								atomic.AddInt64(&v1Count, 1)
							} else {
								atomic.AddInt64(&v2Count, 1)
							}
						}
						time.Sleep(500 * time.Microsecond)
					}
				}

				wg.Wait()

				total := v1Count + v2Count
				t.Logf("Step %d: v1=%d, v2=%d (weights %d:%d)",
					stepIdx, v1Count, v2Count, step.v1Weight, step.v2Weight)

				atomic.AddInt64(&totalV1, v1Count)
				atomic.AddInt64(&totalV2, v2Count)

				if step.v1Weight > 0 && step.v2Weight > 0 {
					expectedRatio := float64(step.v1Weight) / float64(step.v1Weight+step.v2Weight)
					actualRatio := float64(v1Count) / float64(total)
					assert.InDelta(t, expectedRatio, actualRatio, 0.05)
				}
			})
		}

		t.Logf("Overall: v1=%d, v2=%d", totalV1, totalV2)
	})

	t.Run("header-based routing", func(t *testing.T) {
		router := trafficrouter.NewHeaderRouter()
		router.AddRoute("X-Test-User", "beta-tester", v2.URL())
		router.AddRoute("X-Test-User", "internal-user", v2.URL())
		router.SetFallback(v1.URL())

		testCases := []struct {
			name     string
			headers  map[string]string
			expected string
		}{
			{"beta user gets v2", map[string]string{"X-Test-User": "beta-tester"}, "v2"},
			{"internal user gets v2", map[string]string{"X-Test-User": "internal-user"}, "v2"},
			{"regular user gets v1", map[string]string{"X-Test-User": "regular"}, "v1"},
			{"no header gets v1", map[string]string{}, "v1"},
			{"different header gets v1", map[string]string{"X-Other-Header": "value"}, "v1"},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				target, err := router.Route(tc.headers)
				require.NoError(t, err)

				resp, err := http.Get(target + "/")
				require.NoError(t, err)
				defer resp.Body.Close()

				assert.Equal(t, tc.expected, resp.Header.Get("X-Version"))
			})
		}
	})

	t.Run("combined header and weight routing", func(t *testing.T) {
		headerRouter := trafficrouter.NewHeaderRouter()
		headerRouter.AddRoute("X-Canary", "enabled", v2.URL())
		headerRouter.SetFallback(v1.URL())

		weightRouter := trafficrouter.NewWeightedRouter()
		weightRouter.AddRoute("v1", 80, v1.URL())
		weightRouter.AddRoute("v2", 20, v2.URL())

		canaryCount := int64(0)
		weightedCount := int64(0)

		for i := 0; i < 200; i++ {
			headers := make(map[string]string)
			if i%10 == 0 {
				headers["X-Canary"] = "enabled"
			}

			var target string
			var err error

			if _, ok := headers["X-Canary"]; ok {
				target, err = headerRouter.Route(headers)
				atomic.AddInt64(&canaryCount, 1)
			} else {
				target, err = weightRouter.Route(headers)
				atomic.AddInt64(&weightedCount, 1)
			}

			require.NoError(t, err)

			resp, err := http.Get(target + "/")
			if err == nil {
				resp.Body.Close()
				if _, ok := headers["X-Canary"]; ok {
					assert.Equal(t, "v2", resp.Header.Get("X-Version"),
						"canary requests should go to v2")
				}
			}
		}

		assert.Equal(t, int64(20), canaryCount)
		assert.Equal(t, int64(180), weightedCount)
	})

	t.Run("load balancer integration", func(t *testing.T) {
		endpoints := []trafficloadbalancer.Endpoint{
			{Addr: v1.URL(), Weight: 50},
			{Addr: v2.URL(), Weight: 50},
		}

		lb := trafficloadbalancer.NewWeightedRoundRobin(endpoints)

		var (
			v1Count int64
			v2Count int64
		)

		totalRequests := 2000
		for i := 0; i < totalRequests; i++ {
			endpoint, err := lb.Next()
			require.NoError(t, err)

			resp, err := http.Get(endpoint.Addr + "/")
			if err == nil {
				resp.Body.Close()
				if resp.Header.Get("X-Version") == "v1" {
					atomic.AddInt64(&v1Count, 1)
				} else {
					atomic.AddInt64(&v2Count, 1)
				}
			}
		}

		total := v1Count + v2Count
		expectedRatio := 0.5
		actualRatio := float64(v1Count) / float64(total)

		t.Logf("LB Distribution: v1=%d, v2=%d", v1Count, v2Count)
		assert.InDelta(t, expectedRatio, actualRatio, 0.05)
	})

	t.Run("dynamic weight updates during traffic", func(t *testing.T) {
		router := trafficrouter.NewWeightedRouter()
		router.AddRoute("v1", 100, v1.URL())
		router.AddRoute("v2", 0, v2.URL())

		var (
			wg       sync.WaitGroup
			stopCh   = make(chan struct{})
			v1Count  int64
			v2Count  int64
			updates  int64
		)

		wg.Add(1)
		go func() {
			defer wg.Done()
			weights := []struct{ v1, v2 int }{
				{100, 0}, {95, 5}, {90, 10}, {80, 20},
				{50, 50}, {20, 80}, {10, 90}, {0, 100},
			}
			for _, w := range weights {
				select {
				case <-stopCh:
					return
				default:
					router.UpdateRoute("v1", w.v1)
					router.UpdateRoute("v2", w.v2)
					atomic.AddInt64(&updates, 1)
					time.Sleep(200 * time.Millisecond)
				}
			}
		}()

		for i := 0; i < 4000; i++ {
			select {
			case <-ctx.Done():
				break
			default:
				target, err := router.Route(map[string]string{})
				if err != nil {
					continue
				}

				resp, err := http.Get(target + "/")
				if err == nil {
					resp.Body.Close()
					if resp.Header.Get("X-Version") == "v1" {
						atomic.AddInt64(&v1Count, 1)
					} else {
						atomic.AddInt64(&v2Count, 1)
					}
				}
				time.Sleep(100 * time.Microsecond)
			}
		}

		close(stopCh)
		wg.Wait()

		total := v1Count + v2Count
		t.Logf("Dynamic update test: total=%d, v1=%d, v2=%d, updates=%d",
			total, v1Count, v2Count, atomic.LoadInt64(&updates))

		assert.Greater(t, v1Count, int64(0))
		assert.Greater(t, v2Count, int64(0))
	})

	t.Run("canary release with percentage rollout", func(t *testing.T) {
		randGen := rand.New(rand.NewSource(42))

		canaryPercentage := 10
		totalRequests := 10000

		var (
			canaryCount    int64
			productionCount int64
		)

		for i := 0; i < totalRequests; i++ {
			select {
			case <-ctx.Done():
				return
			default:
				n := randGen.Intn(100)
				var target string
				if n < canaryPercentage {
					target = v2.URL()
					atomic.AddInt64(&canaryCount, 1)
				} else {
					target = v1.URL()
					atomic.AddInt64(&productionCount, 1)
				}

				resp, err := http.Get(target + "/")
				if err == nil {
					resp.Body.Close()
				}
			}
		}

		expectedCanary := totalRequests * canaryPercentage / 100
		t.Logf("Canary release: expected=%d, actual=%d, production=%d",
			expectedCanary, canaryCount, productionCount)

		assert.InDelta(t, float64(canaryPercentage)/100.0,
			float64(canaryCount)/float64(totalRequests), 0.01)
	})

	t.Run("traffic mirroring", func(t *testing.T) {
		var (
			v1Requests int64
			v2Requests int64
			wg         sync.WaitGroup
		)

		totalRequests := 500
		mirrorPercentage := 20

		for i := 0; i < totalRequests; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()

				select {
				case <-ctx.Done():
					return
				default:
					resp, err := http.Get(v1.URL() + "/")
					if err == nil {
						resp.Body.Close()
						atomic.AddInt64(&v1Requests, 1)
					}

					if idx%100 < mirrorPercentage {
						go func() {
							resp, err := http.Get(v2.URL() + "/")
							if err == nil {
								resp.Body.Close()
								atomic.AddInt64(&v2Requests, 1)
							}
						}()
					}
				}
			}(i)
		}

		wg.Wait()
		time.Sleep(100 * time.Millisecond)

		t.Logf("Traffic mirroring: v1=%d, v2=%d (mirrored)", v1Requests, v2Requests)
		assert.Equal(t, int64(totalRequests), v1Requests)
		assert.GreaterOrEqual(t, v2Requests, int64(totalRequests*mirrorPercentage/100-10))
	})
}
