//go:build e2e

package e2e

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

type TestService struct {
	version string
	server  *testutils.TestServer
	port    int
	reqCnt  int64
}

func NewTestService(t *testing.T, version string) *TestService {
	ts := &TestService{version: version}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&ts.reqCnt, 1)
		w.Header().Set("X-Service-Version", version)
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"version": "%s", "data": {"id": "123", "name": "test"}}`, version)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "OK")
	})
	mux.HandleFunc("/api/v1/orders", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&ts.reqCnt, 1)
		w.Header().Set("X-Service-Version", version)
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"version": "%s", "orders": []}`, version)
	})

	server, _, port := testutils.StartTestServer(mux)
	ts.server = server
	ts.port = port

	t.Cleanup(func() {
		server.Close()
	})

	return ts
}

func (s *TestService) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.port)
}

func (s *TestService) RequestCount() int64 {
	return atomic.LoadInt64(&s.reqCnt)
}

func (s *TestService) ResetCount() {
	atomic.StoreInt64(&s.reqCnt, 0)
}

func TestE2E_GrayRelease_WeightedRouting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	stable := NewTestService(t, "v1-stable")
	canary := NewTestService(t, "v2-canary")

	t.Logf("Stable service (v1): %s", stable.URL())
	t.Logf("Canary service (v2): %s", canary.URL())

	err := testutils.WaitForHTTP(ctx, stable.URL()+"/health", 10*time.Second)
	require.NoError(t, err)
	err = testutils.WaitForHTTP(ctx, canary.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	router := trafficrouter.NewWeightedRouter()
	router.AddRoute("v1", 100, stable.URL())
	router.AddRoute("v2", 0, canary.URL())

	weightSchedule := []struct {
		v1Weight   int
		v2Weight   int
		duration   time.Duration
		requests   int
		assertFunc func(t *testing.T, v1Count, v2Count int64)
	}{
		{
			v1Weight: 100, v2Weight: 0,
			duration: 2 * time.Second, requests: 500,
			assertFunc: func(t *testing.T, v1Count, v2Count int64) {
				assert.Equal(t, int64(0), v2Count, "should have no canary traffic initially")
				assert.Greater(t, v1Count, int64(0), "should have stable traffic")
			},
		},
		{
			v1Weight: 95, v2Weight: 5,
			duration: 2 * time.Second, requests: 1000,
			assertFunc: func(t *testing.T, v1Count, v2Count int64) {
				total := v1Count + v2Count
				expectedV1Ratio := 0.95
				actualV1Ratio := float64(v1Count) / float64(total)
				assert.InDelta(t, expectedV1Ratio, actualV1Ratio, 0.03,
					"v1 ratio should be ~95%%, got: %.2f", actualV1Ratio)
			},
		},
		{
			v1Weight: 90, v2Weight: 10,
			duration: 2 * time.Second, requests: 2000,
			assertFunc: func(t *testing.T, v1Count, v2Count int64) {
				total := v1Count + v2Count
				expectedV2Ratio := 0.10
				actualV2Ratio := float64(v2Count) / float64(total)
				assert.InDelta(t, expectedV2Ratio, actualV2Ratio, 0.02,
					"v2 ratio should be ~10%%, got: %.2f", actualV2Ratio)
			},
		},
		{
			v1Weight: 70, v2Weight: 30,
			duration: 2 * time.Second, requests: 2000,
			assertFunc: func(t *testing.T, v1Count, v2Count int64) {
				total := v1Count + v2Count
				expectedV2Ratio := 0.30
				actualV2Ratio := float64(v2Count) / float64(total)
				assert.InDelta(t, expectedV2Ratio, actualV2Ratio, 0.03,
					"v2 ratio should be ~30%%, got: %.2f", actualV2Ratio)
			},
		},
		{
			v1Weight: 50, v2Weight: 50,
			duration: 2 * time.Second, requests: 2000,
			assertFunc: func(t *testing.T, v1Count, v2Count int64) {
				total := v1Count + v2Count
				expectedRatio := 0.50
				actualV1Ratio := float64(v1Count) / float64(total)
				assert.InDelta(t, expectedRatio, actualV1Ratio, 0.03,
					"v1 ratio should be ~50%%, got: %.2f", actualV1Ratio)
			},
		},
		{
			v1Weight: 0, v2Weight: 100,
			duration: 2 * time.Second, requests: 1000,
			assertFunc: func(t *testing.T, v1Count, v2Count int64) {
				assert.Equal(t, int64(0), v1Count, "should have no stable traffic after full rollout")
				assert.Greater(t, v2Count, int64(0), "should have canary traffic")
			},
		},
	}

	for stepIdx, step := range weightSchedule {
		t.Run(fmt.Sprintf("step-%d-%d-%d", stepIdx, step.v1Weight, step.v2Weight), func(t *testing.T) {
			router.UpdateRoute("v1", step.v1Weight)
			router.UpdateRoute("v2", step.v2Weight)

			stable.ResetCount()
			canary.ResetCount()

			var wg sync.WaitGroup
			concurrency := 50
			reqPerWorker := step.requests / concurrency

			for i := 0; i < concurrency; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := 0; j < reqPerWorker; j++ {
						select {
						case <-ctx.Done():
							return
						default:
							target, err := router.Route(map[string]string{})
							if err != nil {
								continue
							}

							endpoints := []string{target}
							lb := trafficloadbalancer.NewRoundRobin([]trafficloadbalancer.Endpoint{
								{Addr: target, Weight: 1},
							})

							ep, err := lb.Next()
							if err != nil {
								continue
							}

							resp, err := http.Get(ep.Addr + "/api/v1/users")
							if err == nil {
								resp.Body.Close()
							}
						}
					}
				}()
			}

			wg.Wait()

			v1Count := stable.RequestCount()
			v2Count := canary.RequestCount()

			t.Logf("Step %d (weights %d:%d): total=%d, v1=%d, v2=%d",
				stepIdx, step.v1Weight, step.v2Weight,
				v1Count+v2Count, v1Count, v2Count)

			if step.assertFunc != nil {
				step.assertFunc(t, v1Count, v2Count)
			}
		})
	}

	totalV1 := stable.RequestCount()
	totalV2 := canary.RequestCount()
	t.Logf("E2E Gray Release Complete: v1 total=%d, v2 total=%d", totalV1, totalV2)
	assert.Greater(t, totalV1, int64(0))
	assert.Greater(t, totalV2, int64(0))
}

func TestE2E_GrayRelease_HeaderBasedRouting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stable := NewTestService(t, "v1-stable")
	beta := NewTestService(t, "v2-beta")

	t.Logf("Stable service (v1): %s", stable.URL())
	t.Logf("Beta service (v2): %s", beta.URL())

	err := testutils.WaitForHTTP(ctx, stable.URL()+"/health", 10*time.Second)
	require.NoError(t, err)
	err = testutils.WaitForHTTP(ctx, beta.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	headerRouter := trafficrouter.NewHeaderRouter()
	headerRouter.AddRoute("X-User-Group", "beta-testers", beta.URL())
	headerRouter.AddRoute("X-User-Group", "internal-employees", beta.URL())
	headerRouter.SetFallback(stable.URL())

	t.Run("beta testers get v2", func(t *testing.T) {
		headers := map[string]string{
			"X-User-Group": "beta-testers",
		}

		for i := 0; i < 100; i++ {
			target, err := headerRouter.Route(headers)
			require.NoError(t, err)

			req, err := http.NewRequest("GET", target+"/api/v1/users", nil)
			require.NoError(t, err)
			for k, v := range headers {
				req.Header.Set(k, v)
			}

			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "v2-beta", resp.Header.Get("X-Service-Version"))
		}
	})

	t.Run("regular users get v1", func(t *testing.T) {
		headers := map[string]string{
			"X-User-Group": "regular-users",
		}

		for i := 0; i < 100; i++ {
			target, err := headerRouter.Route(headers)
			require.NoError(t, err)

			req, err := http.NewRequest("GET", target+"/api/v1/users", nil)
			require.NoError(t, err)
			for k, v := range headers {
				req.Header.Set(k, v)
			}

			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "v1-stable", resp.Header.Get("X-Service-Version"))
		}
	})

	t.Run("no header users get v1", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			target, err := headerRouter.Route(map[string]string{})
			require.NoError(t, err)

			resp, err := http.Get(target + "/api/v1/users")
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "v1-stable", resp.Header.Get("X-Service-Version"))
		}
	})

	t.Run("mixed traffic simulation", func(t *testing.T) {
		userGroups := []string{"beta-testers", "internal-employees", "regular-users", "premium-users"}

		var (
			wg            sync.WaitGroup
			v1Count       int64
			v2Count       int64
			totalRequests = 2000
			concurrency   = 20
		)

		randGen := rand.New(rand.NewSource(time.Now().UnixNano()))

		for i := 0; i < concurrency; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < totalRequests/concurrency; j++ {
					select {
					case <-ctx.Done():
						return
					default:
						userGroup := userGroups[randGen.Intn(len(userGroups))]
						headers := map[string]string{
							"X-User-Group": userGroup,
						}

						target, err := headerRouter.Route(headers)
						if err != nil {
							continue
						}

						req, err := http.NewRequest("GET", target+"/api/v1/orders", nil)
						if err != nil {
							continue
						}
						for k, v := range headers {
							req.Header.Set(k, v)
						}

						resp, err := http.DefaultClient.Do(req)
						if err == nil {
							resp.Body.Close()
							if resp.Header.Get("X-Service-Version") == "v1-stable" {
								atomic.AddInt64(&v1Count, 1)
							} else {
								atomic.AddInt64(&v2Count, 1)
							}
						}
					}
				}
			}()
		}

		wg.Wait()

		t.Logf("Mixed traffic: v1=%d, v2=%d", v1Count, v2Count)
		assert.Greater(t, v1Count, int64(0))
		assert.Greater(t, v2Count, int64(0))
	})
}

func TestE2E_GrayRelease_CanaryPercentage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stable := NewTestService(t, "v1")
	canary := NewTestService(t, "v2-canary")

	err := testutils.WaitForHTTP(ctx, stable.URL()+"/health", 10*time.Second)
	require.NoError(t, err)
	err = testutils.WaitForHTTP(ctx, canary.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	testCases := []struct {
		name       string
		percentage int
		requests   int
		tolerance  float64
	}{
		{"1% canary", 1, 10000, 0.01},
		{"5% canary", 5, 10000, 0.01},
		{"25% canary", 25, 10000, 0.02},
		{"50% canary", 50, 10000, 0.02},
	}

	randGen := rand.New(rand.NewSource(42))

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			stable.ResetCount()
			canary.ResetCount()

			var wg sync.WaitGroup
			concurrency := 50
			reqPerWorker := tc.requests / concurrency

			for i := 0; i < concurrency; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := 0; j < reqPerWorker; j++ {
						select {
						case <-ctx.Done():
							return
						default:
							n := randGen.Intn(100)
							var target string
							if n < tc.percentage {
								target = canary.URL()
							} else {
								target = stable.URL()
							}

							resp, err := http.Get(target + "/api/v1/users")
							if err == nil {
								resp.Body.Close()
							}
						}
					}
				}()
			}

			wg.Wait()

			v1Count := stable.RequestCount()
			v2Count := canary.RequestCount()
			total := v1Count + v2Count

			actualPercentage := float64(v2Count) / float64(total) * 100
			t.Logf("%s: expected=%d%%, actual=%.2f%% (v1=%d, v2=%d)",
				tc.name, tc.percentage, actualPercentage, v1Count, v2Count)

			assert.InDelta(t, float64(tc.percentage)/100.0,
				float64(v2Count)/float64(total), tc.tolerance)
		})
	}
}

func TestE2E_GrayRelease_LoadBalancerIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	v1Instances := []*TestService{
		NewTestService(t, "v1-inst1"),
		NewTestService(t, "v1-inst2"),
		NewTestService(t, "v1-inst3"),
	}

	v2Instances := []*TestService{
		NewTestService(t, "v2-inst1"),
		NewTestService(t, "v2-inst2"),
	}

	for _, inst := range append(v1Instances, v2Instances...) {
		err := testutils.WaitForHTTP(ctx, inst.URL()+"/health", 10*time.Second)
		require.NoError(t, err)
	}

	v1Endpoints := make([]trafficloadbalancer.Endpoint, len(v1Instances))
	for i, inst := range v1Instances {
		v1Endpoints[i] = trafficloadbalancer.Endpoint{
			Addr:   inst.URL(),
			Weight: 1,
		}
	}

	v2Endpoints := make([]trafficloadbalancer.Endpoint, len(v2Instances))
	for i, inst := range v2Instances {
		v2Endpoints[i] = trafficloadbalancer.Endpoint{
			Addr:   inst.URL(),
			Weight: 1,
		}
	}

	v1LB := trafficloadbalancer.NewRoundRobin(v1Endpoints)
	v2LB := trafficloadbalancer.NewRoundRobin(v2Endpoints)

	weightRouter := trafficrouter.NewWeightedRouter()
	weightRouter.AddRoute("v1", 80, "v1")
	weightRouter.AddRoute("v2", 20, "v2")

	totalRequests := 5000
	results := make(map[string]int64)
	var mu sync.Mutex

	var wg sync.WaitGroup
	concurrency := 50
	reqPerWorker := totalRequests / concurrency

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < reqPerWorker; j++ {
				select {
				case <-ctx.Done():
					return
				default:
					routeName, err := weightRouter.Route(map[string]string{})
					if err != nil {
						continue
					}

					var ep *trafficloadbalancer.Endpoint
					if routeName == "v1" {
						ep, err = v1LB.Next()
					} else {
						ep, err = v2LB.Next()
					}
					if err != nil {
						continue
					}

					resp, err := http.Get(ep.Addr + "/api/v1/users")
					if err == nil {
						resp.Body.Close()
						version := resp.Header.Get("X-Service-Version")
						mu.Lock()
						results[version]++
						mu.Unlock()
					}
				}
			}
		}()
	}

	wg.Wait()

	t.Log("Load distribution:")
	var total int64
	for version, count := range results {
		total += count
		t.Logf("  %s: %d requests", version, count)
	}

	for _, inst := range v1Instances {
		assert.Greater(t, inst.RequestCount(), int64(0),
			"v1 instance should have received requests")
	}

	for _, inst := range v2Instances {
		assert.Greater(t, inst.RequestCount(), int64(0),
			"v2 instance should have received requests")
	}

	assert.Equal(t, int64(totalRequests), total)

	v1Total := int64(0)
	v2Total := int64(0)
	for version, count := range results {
		if len(version) >= 2 && version[:2] == "v1" {
			v1Total += count
		} else {
			v2Total += count
		}
	}

	v1Ratio := float64(v1Total) / float64(total)
	v2Ratio := float64(v2Total) / float64(total)

	t.Logf("Version split: v1=%.2f%%, v2=%.2f%%", v1Ratio*100, v2Ratio*100)

	assert.InDelta(t, 0.80, v1Ratio, 0.05)
	assert.InDelta(t, 0.20, v2Ratio, 0.05)
}
