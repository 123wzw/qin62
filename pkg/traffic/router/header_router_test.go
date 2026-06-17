package router

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewHeaderRouter(t *testing.T) {
	t.Run("create with targets and rules", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(targets, rules)
		assert.NotNil(t, hr)
		assert.Equal(t, 2, len(hr.GetTargets()))
		assert.Equal(t, 1, len(hr.GetRules()))
	})

	t.Run("create with no targets", func(t *testing.T) {
		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(nil, rules)
		assert.NotNil(t, hr)
		assert.Equal(t, 0, len(hr.GetTargets()))
	})

	t.Run("create with no rules", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
		}

		hr := NewHeaderRouter(targets, nil)
		assert.NotNil(t, hr)
		assert.Equal(t, 0, len(hr.GetRules()))
	})
}

func TestHeaderRouter_Route(t *testing.T) {
	t.Run("match header rule", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
			{HeaderName: "X-User-Type", HeaderValue: "free", TargetAddr: "127.0.0.1:8081"},
		}

		hr := NewHeaderRouter(targets, rules)

		req := httptest.NewRequest("GET", "/api/test", nil)
		req.Header.Set("X-User-Type", "premium")

		target, err := hr.Route(req)
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8080", target.Addr)
	})

	t.Run("fallback to first target when no rule matches", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(targets, rules)

		req := httptest.NewRequest("GET", "/api/test", nil)
		req.Header.Set("X-User-Type", "unknown")

		target, err := hr.Route(req)
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8080", target.Addr)
	})

	t.Run("no route when no targets", func(t *testing.T) {
		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(nil, rules)

		req := httptest.NewRequest("GET", "/api/test", nil)
		req.Header.Set("X-User-Type", "premium")

		target, err := hr.Route(req)
		assert.Error(t, err)
		assert.Equal(t, ErrNoRoute, err)
		assert.Nil(t, target)
	})

	t.Run("rule target not found falls back to first target", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
		}

		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "non-existent:8080"},
		}

		hr := NewHeaderRouter(targets, rules)

		req := httptest.NewRequest("GET", "/api/test", nil)
		req.Header.Set("X-User-Type", "premium")

		target, err := hr.Route(req)
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8080", target.Addr)
	})

	t.Run("multiple rules matching first wins", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8081"},
		}

		hr := NewHeaderRouter(targets, rules)

		req := httptest.NewRequest("GET", "/api/test", nil)
		req.Header.Set("X-User-Type", "premium")

		target, err := hr.Route(req)
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8080", target.Addr)
	})
}

func TestHeaderRouter_AddRule(t *testing.T) {
	t.Run("add new rule", func(t *testing.T) {
		hr := NewHeaderRouter(nil, nil)

		hr.AddRule(HeaderRule{
			HeaderName:  "X-Canary",
			HeaderValue: "true",
			TargetAddr:  "127.0.0.1:9090",
		})

		assert.Equal(t, 1, len(hr.GetRules()))
		assert.Equal(t, "X-Canary", hr.GetRules()[0].HeaderName)
	})
}

func TestHeaderRouter_RemoveRule(t *testing.T) {
	t.Run("remove existing rule", func(t *testing.T) {
		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
			{HeaderName: "X-User-Type", HeaderValue: "free", TargetAddr: "127.0.0.1:8081"},
		}

		hr := NewHeaderRouter(nil, rules)

		hr.RemoveRule("X-User-Type", "premium")
		assert.Equal(t, 1, len(hr.GetRules()))
		assert.Equal(t, "free", hr.GetRules()[0].HeaderValue)
	})

	t.Run("remove non-existent rule", func(t *testing.T) {
		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(nil, rules)

		hr.RemoveRule("X-User-Type", "free")
		assert.Equal(t, 1, len(hr.GetRules()))
	})
}

func TestHeaderRouter_GetRules(t *testing.T) {
	t.Run("get rules returns copy", func(t *testing.T) {
		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(nil, rules)
		got := hr.GetRules()

		got[0].HeaderValue = "modified"

		got2 := hr.GetRules()
		assert.Equal(t, "premium", got2[0].HeaderValue)
	})
}

func TestHeaderRouter_Concurrent(t *testing.T) {
	t.Run("concurrent route calls", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		rules := []HeaderRule{
			{HeaderName: "X-User-Type", HeaderValue: "premium", TargetAddr: "127.0.0.1:8080"},
		}

		hr := NewHeaderRouter(targets, rules)

		var wg sync.WaitGroup
		for i := 0; i < 100; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				req := httptest.NewRequest("GET", "/api/test", nil)
				if idx%2 == 0 {
					req.Header.Set("X-User-Type", "premium")
				} else {
					req.Header.Set("X-User-Type", "free")
				}

				target, err := hr.Route(req)
				assert.NoError(t, err)
				assert.NotNil(t, target)
			}(i)
		}

		wg.Wait()
	})

	t.Run("concurrent add/remove rules and route", func(t *testing.T) {
		hr := NewHeaderRouter([]RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
		}, nil)

		var wg sync.WaitGroup
		stop := make(chan struct{})

		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				select {
				case <-stop:
					return
				default:
					hr.AddRule(HeaderRule{
						HeaderName:  "X-Test",
						HeaderValue: "value",
						TargetAddr:  "127.0.0.1:8080",
					})
					hr.RemoveRule("X-Test", "value")
				}
			}
		}()

		for i := 0; i < 1000; i++ {
			req := httptest.NewRequest("GET", "/api/test", nil)
			hr.Route(req)
		}

		close(stop)
		wg.Wait()
	})
}
