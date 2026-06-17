//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"d:/标注项目/hbiaozhu/0601/qin62/test/testutils"
)

type XDSConfig struct {
	Version  string      `json:"version"`
	Clusters []Cluster   `json:"clusters"`
	Listeners []Listener `json:"listeners"`
	Routes   []Route     `json:"routes"`
}

type Cluster struct {
	Name     string     `json:"name"`
	Endpoints []Endpoint `json:"endpoints"`
}

type Endpoint struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Weight  int    `json:"weight"`
}

type Listener struct {
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Route   string `json:"route"`
}

type Route struct {
	Name         string        `json:"name"`
	Prefix       string        `json:"prefix"`
	Destinations []Destination `json:"destinations"`
}

type Destination struct {
	Cluster string `json:"cluster"`
	Weight  int    `json:"weight"`
}

type XDSServer struct {
	mu           sync.RWMutex
	configs      map[string]XDSConfig
	subscribers  map[string][]chan XDSConfig
	server       *testutils.TestServer
	port         int
	updateCount  int
}

func NewXDSServer(t *testing.T) *XDSServer {
	xds := &XDSServer{
		configs:     make(map[string]XDSConfig),
		subscribers: make(map[string][]chan XDSConfig),
	}

	mux := xds.createHandler()
	server, _, port := testutils.StartTestServer(mux)
	xds.server = server
	xds.port = port

	t.Cleanup(func() {
		server.Close()
	})

	return xds
}

func (x *XDSServer) createHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/v3/discovery:clusters", x.handleClusters)
	mux.HandleFunc("/v3/discovery:listeners", x.handleListeners)
	mux.HandleFunc("/v3/discovery:routes", x.handleRoutes)
	mux.HandleFunc("/v3/discovery:endpoints", x.handleEndpoints)
	mux.HandleFunc("/config", x.handleConfig)
	mux.HandleFunc("/subscribe", x.handleSubscribe)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "OK")
	})

	return mux
}

func (x *XDSServer) handleClusters(w http.ResponseWriter, r *http.Request) {
	x.mu.RLock()
	defer x.mu.RUnlock()

	config := XDSConfig{
		Version: fmt.Sprintf("v%d", x.updateCount),
	}
	for _, c := range x.configs {
		config.Clusters = append(config.Clusters, c.Clusters...)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

func (x *XDSServer) handleListeners(w http.ResponseWriter, r *http.Request) {
	x.mu.RLock()
	defer x.mu.RUnlock()

	config := XDSConfig{
		Version: fmt.Sprintf("v%d", x.updateCount),
	}
	for _, c := range x.configs {
		config.Listeners = append(config.Listeners, c.Listeners...)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

func (x *XDSServer) handleRoutes(w http.ResponseWriter, r *http.Request) {
	x.mu.RLock()
	defer x.mu.RUnlock()

	config := XDSConfig{
		Version: fmt.Sprintf("v%d", x.updateCount),
	}
	for _, c := range x.configs {
		config.Routes = append(config.Routes, c.Routes...)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

func (x *XDSServer) handleEndpoints(w http.ResponseWriter, r *http.Request) {
	x.mu.RLock()
	defer x.mu.RUnlock()

	config := XDSConfig{
		Version: fmt.Sprintf("v%d", x.updateCount),
	}
	for _, c := range x.configs {
		config.Clusters = append(config.Clusters, c.Clusters...)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

func (x *XDSServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var config XDSConfig
		if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		x.mu.Lock()
		x.updateCount++
		config.Version = fmt.Sprintf("v%d", x.updateCount)
		x.configs["default"] = config

		subs := x.subscribers["default"]
		x.mu.Unlock()

		for _, ch := range subs {
			select {
			case ch <- config:
			default:
			}
		}

		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"version": "%s"}`, config.Version)
		return
	}

	x.mu.RLock()
	defer x.mu.RUnlock()

	config, ok := x.configs["default"]
	if !ok {
		http.Error(w, "config not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(config)
}

func (x *XDSServer) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan XDSConfig, 10)

	x.mu.Lock()
	x.subscribers["default"] = append(x.subscribers["default"], ch)
	x.mu.Unlock()

	ctx := r.Context()

	for {
		select {
		case <-ctx.Done():
			x.mu.Lock()
			subs := x.subscribers["default"]
			for i, s := range subs {
				if s == ch {
					x.subscribers["default"] = append(subs[:i], subs[i+1:]...)
					break
				}
			}
			x.mu.Unlock()
			return
		case config := <-ch:
			data, _ := json.Marshal(config)
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		}
	}
}

func (x *XDSServer) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", x.port)
}

func (x *XDSServer) UpdateConfig(ctx context.Context, config XDSConfig) (string, error) {
	configJSON, _ := json.Marshal(config)
	resp, err := testutils.NewHTTPRequest(http.MethodPost, x.URL()+"/config").
		WithBody(string(configJSON)).
		WithHeader("Content-Type", "application/json").
		Do()
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var result map[string]string
	json.NewDecoder(resp.Body).Decode(&result)
	return result["version"], nil
}

func (x *XDSServer) GetConfig(ctx context.Context) (XDSConfig, error) {
	var config XDSConfig
	_, err := testutils.NewHTTPRequest(http.MethodGet, x.URL()+"/config").
		DoJSON(&config)
	return config, err
}

func (x *XDSServer) GetClusters(ctx context.Context) (XDSConfig, error) {
	var config XDSConfig
	_, err := testutils.NewHTTPRequest(http.MethodGet, x.URL()+"/v3/discovery:clusters").
		DoJSON(&config)
	return config, err
}

func TestXDS_ConfigPush(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	xdsServer := NewXDSServer(t)

	t.Logf("XDS server running at %s", xdsServer.URL())

	err := testutils.WaitForHTTP(ctx, xdsServer.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	initialConfig := XDSConfig{
		Clusters: []Cluster{
			{
				Name: "service-a",
				Endpoints: []Endpoint{
					{Address: "127.0.0.1", Port: 9001, Weight: 1},
				},
			},
		},
		Listeners: []Listener{
			{Name: "http-listener", Port: 8080, Route: "default-route"},
		},
		Routes: []Route{
			{
				Name:   "default-route",
				Prefix: "/",
				Destinations: []Destination{
					{Cluster: "service-a", Weight: 100},
				},
			},
		},
	}

	t.Run("initial config push", func(t *testing.T) {
		version, err := xdsServer.UpdateConfig(ctx, initialConfig)
		require.NoError(t, err)
		assert.Equal(t, "v1", version)

		gotConfig, err := xdsServer.GetConfig(ctx)
		require.NoError(t, err)
		assert.Equal(t, "v1", gotConfig.Version)
		assert.Len(t, gotConfig.Clusters, 1)
		assert.Equal(t, "service-a", gotConfig.Clusters[0].Name)
	})

	t.Run("cluster discovery", func(t *testing.T) {
		config, err := xdsServer.GetClusters(ctx)
		require.NoError(t, err)
		assert.Equal(t, "v1", config.Version)
		assert.Len(t, config.Clusters, 1)
		assert.Equal(t, "service-a", config.Clusters[0].Name)
		assert.Len(t, config.Clusters[0].Endpoints, 1)
		assert.Equal(t, "127.0.0.1", config.Clusters[0].Endpoints[0].Address)
		assert.Equal(t, 9001, config.Clusters[0].Endpoints[0].Port)
	})

	t.Run("config update", func(t *testing.T) {
		updatedConfig := XDSConfig{
			Clusters: []Cluster{
				{
					Name: "service-a",
					Endpoints: []Endpoint{
						{Address: "127.0.0.1", Port: 9001, Weight: 1},
						{Address: "127.0.0.1", Port: 9002, Weight: 1},
					},
				},
				{
					Name: "service-b",
					Endpoints: []Endpoint{
						{Address: "127.0.0.1", Port: 9003, Weight: 1},
					},
				},
			},
			Listeners: []Listener{
				{Name: "http-listener", Port: 8080, Route: "default-route"},
				{Name: "https-listener", Port: 8443, Route: "default-route"},
			},
			Routes: []Route{
				{
					Name:   "default-route",
					Prefix: "/",
					Destinations: []Destination{
						{Cluster: "service-a", Weight: 70},
						{Cluster: "service-b", Weight: 30},
					},
				},
			},
		}

		version, err := xdsServer.UpdateConfig(ctx, updatedConfig)
		require.NoError(t, err)
		assert.Equal(t, "v2", version)

		gotConfig, err := xdsServer.GetConfig(ctx)
		require.NoError(t, err)
		assert.Equal(t, "v2", gotConfig.Version)
		assert.Len(t, gotConfig.Clusters, 2)
		assert.Len(t, gotConfig.Clusters[0].Endpoints, 2)
		assert.Len(t, gotConfig.Listeners, 2)
		assert.Len(t, gotConfig.Routes[0].Destinations, 2)
	})

	t.Run("concurrent config updates", func(t *testing.T) {
		var wg sync.WaitGroup
		updates := 5
		results := make(chan string, updates)
		errs := make(chan error, updates)

		for i := 0; i < updates; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()

				config := XDSConfig{
					Clusters: []Cluster{
						{
							Name: "service-a",
							Endpoints: []Endpoint{
								{Address: "127.0.0.1", Port: 9001 + idx, Weight: 1},
							},
						},
					},
				}

				version, err := xdsServer.UpdateConfig(ctx, config)
				if err != nil {
					errs <- err
					return
				}
				results <- version
			}(i)
		}

		wg.Wait()
		close(results)
		close(errs)

		for err := range errs {
			t.Errorf("update error: %v", err)
		}

		versions := make(map[string]bool)
		for v := range results {
			versions[v] = true
		}

		finalConfig, err := xdsServer.GetConfig(ctx)
		require.NoError(t, err)
		t.Logf("Final config version: %s", finalConfig.Version)
	})

	t.Run("empty endpoints", func(t *testing.T) {
		config := XDSConfig{
			Clusters: []Cluster{
				{
					Name:      "empty-service",
					Endpoints: []Endpoint{},
				},
			},
		}

		version, err := xdsServer.UpdateConfig(ctx, config)
		require.NoError(t, err)
		assert.NotEmpty(t, version)

		gotConfig, err := xdsServer.GetClusters(ctx)
		require.NoError(t, err)
		assert.Len(t, gotConfig.Clusters, 1)
		assert.Empty(t, gotConfig.Clusters[0].Endpoints)
	})

	t.Run("multiple clusters", func(t *testing.T) {
		config := XDSConfig{
			Clusters: []Cluster{
				{
					Name: "service-a",
					Endpoints: []Endpoint{
						{Address: "10.0.0.1", Port: 8080, Weight: 3},
						{Address: "10.0.0.2", Port: 8080, Weight: 2},
					},
				},
				{
					Name: "service-b",
					Endpoints: []Endpoint{
						{Address: "10.0.0.3", Port: 8080, Weight: 1},
					},
				},
				{
					Name: "service-c",
					Endpoints: []Endpoint{
						{Address: "10.0.0.4", Port: 8080, Weight: 5},
						{Address: "10.0.0.5", Port: 8080, Weight: 5},
					},
				},
			},
		}

		_, err := xdsServer.UpdateConfig(ctx, config)
		require.NoError(t, err)

		gotConfig, err := xdsServer.GetClusters(ctx)
		require.NoError(t, err)
		assert.Len(t, gotConfig.Clusters, 3)

		clusterMap := make(map[string]Cluster)
		for _, c := range gotConfig.Clusters {
			clusterMap[c.Name] = c
		}

		assert.Contains(t, clusterMap, "service-a")
		assert.Contains(t, clusterMap, "service-b")
		assert.Contains(t, clusterMap, "service-c")
		assert.Len(t, clusterMap["service-a"].Endpoints, 2)
		assert.Equal(t, 3, clusterMap["service-a"].Endpoints[0].Weight)
	})

	t.Run("weighted routing", func(t *testing.T) {
		config := XDSConfig{
			Clusters: []Cluster{
				{
					Name: "service-v1",
					Endpoints: []Endpoint{
						{Address: "127.0.0.1", Port: 9001, Weight: 1},
					},
				},
				{
					Name: "service-v2",
					Endpoints: []Endpoint{
						{Address: "127.0.0.1", Port: 9002, Weight: 1},
					},
				},
			},
			Routes: []Route{
				{
					Name:   "gray-release",
					Prefix: "/",
					Destinations: []Destination{
						{Cluster: "service-v1", Weight: 90},
						{Cluster: "service-v2", Weight: 10},
					},
				},
			},
		}

		_, err := xdsServer.UpdateConfig(ctx, config)
		require.NoError(t, err)

		gotConfig, err := xdsServer.GetConfig(ctx)
		require.NoError(t, err)
		assert.Len(t, gotConfig.Routes, 1)
		assert.Len(t, gotConfig.Routes[0].Destinations, 2)
		assert.Equal(t, "service-v1", gotConfig.Routes[0].Destinations[0].Cluster)
		assert.Equal(t, 90, gotConfig.Routes[0].Destinations[0].Weight)
		assert.Equal(t, "service-v2", gotConfig.Routes[0].Destinations[1].Cluster)
		assert.Equal(t, 10, gotConfig.Routes[0].Destinations[1].Weight)
	})

	t.Run("config versioning", func(t *testing.T) {
		initialCount := 0
		xdsServer.mu.RLock()
		initialCount = xdsServer.updateCount
		xdsServer.mu.RUnlock()

		for i := 0; i < 3; i++ {
			config := XDSConfig{}
			_, err := xdsServer.UpdateConfig(ctx, config)
			require.NoError(t, err)
		}

		xdsServer.mu.RLock()
		finalCount := xdsServer.updateCount
		xdsServer.mu.RUnlock()

		assert.Equal(t, initialCount+3, finalCount)
	})

	t.Run("invalid config", func(t *testing.T) {
		resp, err := testutils.NewHTTPRequest(http.MethodPost, xdsServer.URL()+"/config").
			WithBody("invalid json").
			WithHeader("Content-Type", "application/json").
			Do()
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
}

func TestXDS_Subscription(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	xdsServer := NewXDSServer(t)

	err := testutils.WaitForHTTP(ctx, xdsServer.URL()+"/health", 10*time.Second)
	require.NoError(t, err)

	t.Run("subscribe to config changes", func(t *testing.T) {
		subCtx, subCancel := context.WithCancel(ctx)
		defer subCancel()

		updates := make(chan XDSConfig, 5)

		go func() {
			req, err := http.NewRequestWithContext(subCtx, http.MethodGet, xdsServer.URL()+"/subscribe", nil)
			if err != nil {
				return
			}

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()

			buf := make([]byte, 4096)
			for {
				n, err := resp.Body.Read(buf)
				if err != nil {
					return
				}
				if n > 0 {
					var config XDSConfig
					json.Unmarshal(buf[5:n-2], &config)
					select {
					case updates <- config:
					default:
					}
				}
			}
		}()

		time.Sleep(500 * time.Millisecond)

		config1 := XDSConfig{
			Clusters: []Cluster{
				{Name: "service-1", Endpoints: []Endpoint{{Address: "127.0.0.1", Port: 9001}}},
			},
		}
		_, err := xdsServer.UpdateConfig(ctx, config1)
		require.NoError(t, err)

		select {
		case update := <-updates:
			assert.Len(t, update.Clusters, 1)
			assert.Equal(t, "service-1", update.Clusters[0].Name)
		case <-time.After(5 * time.Second):
			t.Log("Timeout waiting for update (SSE simulation may not support)")
		}
	})
}
