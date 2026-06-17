package router

import (
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNewWeightedRouter(t *testing.T) {
	t.Run("create with targets", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 70},
			{Addr: "127.0.0.1:8081", Weight: 30},
		}

		wr := NewWeightedRouter(targets)
		assert.NotNil(t, wr)
		assert.Equal(t, 2, len(wr.GetTargets()))
	})

	t.Run("create with no targets", func(t *testing.T) {
		wr := NewWeightedRouter(nil)
		assert.NotNil(t, wr)
		assert.Equal(t, 0, len(wr.GetTargets()))
	})
}

func TestWeightedRouter_Route(t *testing.T) {
	t.Run("weighted distribution", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 70},
			{Addr: "127.0.0.1:8081", Weight: 30},
		}

		wr := &WeightedRouter{
			r: rand.New(rand.NewSource(42)),
		}
		for _, t := range targets {
			wr.AddTarget(t)
		}

		counts := make(map[string]int)
		total := 10000

		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < total; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		assert.InDelta(t, 7000, counts["127.0.0.1:8080"], 500)
		assert.InDelta(t, 3000, counts["127.0.0.1:8081"], 500)
	})

	t.Run("equal weights", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		wr := &WeightedRouter{
			r: rand.New(rand.NewSource(123)),
		}
		for _, t := range targets {
			wr.AddTarget(t)
		}

		counts := make(map[string]int)
		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 3000; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		for _, count := range counts {
			assert.InDelta(t, 1000, count, 150)
		}
	})

	t.Run("zero or negative weights default to 1", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 0},
			{Addr: "127.0.0.1:8081", Weight: -1},
			{Addr: "127.0.0.1:8082", Weight: 2},
		}

		wr := &WeightedRouter{
			r: rand.New(rand.NewSource(456)),
		}
		for _, t := range targets {
			wr.AddTarget(t)
		}

		counts := make(map[string]int)
		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 4000; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		assert.InDelta(t, 1000, counts["127.0.0.1:8080"], 200)
		assert.InDelta(t, 1000, counts["127.0.0.1:8081"], 200)
		assert.InDelta(t, 2000, counts["127.0.0.1:8082"], 200)
	})

	t.Run("single target", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 100},
		}

		wr := NewWeightedRouter(targets)
		req := httptest.NewRequest("GET", "/api/test", nil)

		for i := 0; i < 100; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			assert.Equal(t, "127.0.0.1:8080", target.Addr)
		}
	})

	t.Run("no route when no targets", func(t *testing.T) {
		wr := NewWeightedRouter(nil)
		req := httptest.NewRequest("GET", "/api/test", nil)

		target, err := wr.Route(req)
		assert.Error(t, err)
		assert.Equal(t, ErrNoRoute, err)
		assert.Nil(t, target)
	})

	t.Run("canary release weights", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "stable:8080", Weight: 90},
			{Addr: "canary:8080", Weight: 10},
		}

		wr := &WeightedRouter{
			r: rand.New(rand.NewSource(789)),
		}
		for _, t := range targets {
			wr.AddTarget(t)
		}

		counts := make(map[string]int)
		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 10000; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		assert.InDelta(t, 9000, counts["stable:8080"], 300)
		assert.InDelta(t, 1000, counts["canary:8080"], 300)
	})
}

func TestWeightedRouter_DynamicUpdates(t *testing.T) {
	t.Run("add target affects distribution", func(t *testing.T) {
		wr := NewWeightedRouter([]RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 50},
		})

		wr.AddTarget(RouteTarget{
			Addr:   "127.0.0.1:8081",
			Weight: 50,
		})

		counts := make(map[string]int)
		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 2000; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		assert.InDelta(t, 1000, counts["127.0.0.1:8080"], 200)
		assert.InDelta(t, 1000, counts["127.0.0.1:8081"], 200)
	})

	t.Run("remove target affects distribution", func(t *testing.T) {
		wr := NewWeightedRouter([]RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 33},
			{Addr: "127.0.0.1:8081", Weight: 33},
			{Addr: "127.0.0.1:8082", Weight: 34},
		})

		wr.RemoveTarget("127.0.0.1:8081")

		counts := make(map[string]int)
		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 2000; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		assert.Equal(t, 2, len(counts))
		assert.NotContains(t, counts, "127.0.0.1:8081")
	})

	t.Run("update existing target weight", func(t *testing.T) {
		wr := NewWeightedRouter([]RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 50},
			{Addr: "127.0.0.1:8081", Weight: 50},
		})

		wr.AddTarget(RouteTarget{
			Addr:   "127.0.0.1:8080",
			Weight: 75,
		})

		counts := make(map[string]int)
		req := httptest.NewRequest("GET", "/api/test", nil)
		for i := 0; i < 4000; i++ {
			target, err := wr.Route(req)
			assert.NoError(t, err)
			counts[target.Addr]++
		}

		assert.InDelta(t, 3000, counts["127.0.0.1:8080"], 300)
		assert.InDelta(t, 1000, counts["127.0.0.1:8081"], 300)
	})
}

func TestWeightedRouter_Concurrent(t *testing.T) {
	t.Run("concurrent route calls", func(t *testing.T) {
		targets := []RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 70},
			{Addr: "127.0.0.1:8081", Weight: 30},
		}

		wr := NewWeightedRouter(targets)

		var wg sync.WaitGroup
		results := make(chan string, 10000)

		for i := 0; i < 10000; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := httptest.NewRequest("GET", "/api/test", nil)
				target, err := wr.Route(req)
				if err == nil {
					results <- target.Addr
				}
			}()
		}

		wg.Wait()
		close(results)

		counts := make(map[string]int)
		for addr := range results {
			counts[addr]++
		}

		assert.InDelta(t, 7000, counts["127.0.0.1:8080"], 500)
		assert.InDelta(t, 3000, counts["127.0.0.1:8081"], 500)
	})

	t.Run("concurrent update and route", func(t *testing.T) {
		wr := NewWeightedRouter([]RouteTarget{
			{Addr: "127.0.0.1:8080", Weight: 1},
		})

		var wg sync.WaitGroup
		stop := make(chan struct{})

		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				select {
				case <-stop:
					return
				default:
					wr.AddTarget(RouteTarget{
						Addr:   "127.0.0.1:8081",
						Weight: 1,
					})
					wr.RemoveTarget("127.0.0.1:8081")
					time.Sleep(time.Millisecond)
				}
			}
		}()

		for i := 0; i < 1000; i++ {
			req := httptest.NewRequest("GET", "/api/test", nil)
			target, err := wr.Route(req)
			if err == nil {
				assert.NotEmpty(t, target.Addr)
			}
		}

		close(stop)
		wg.Wait()
	})
}
