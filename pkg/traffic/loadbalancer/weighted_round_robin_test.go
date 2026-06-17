package loadbalancer

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewWeightedRoundRobin(t *testing.T) {
	t.Run("create with weighted endpoints", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 3},
			{Addr: "127.0.0.1:8081", Weight: 2},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		wrr := NewWeightedRoundRobin(endpoints)
		assert.NotNil(t, wrr)
		assert.Equal(t, 3, len(wrr.GetEndpoints()))
	})

	t.Run("create with empty endpoints", func(t *testing.T) {
		wrr := NewWeightedRoundRobin(nil)
		assert.NotNil(t, wrr)
		assert.Equal(t, 0, len(wrr.GetEndpoints()))
	})
}

func TestWeightedRoundRobin_Next(t *testing.T) {
	t.Run("weighted distribution", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 3},
			{Addr: "127.0.0.1:8081", Weight: 2},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		wrr := NewWeightedRoundRobin(endpoints)

		counts := make(map[string]int)
		total := 6000

		for i := 0; i < total; i++ {
			ep, err := wrr.Next()
			assert.NoError(t, err)
			counts[ep.Addr]++
		}

		assert.InDelta(t, 3000, counts["127.0.0.1:8080"], 100)
		assert.InDelta(t, 2000, counts["127.0.0.1:8081"], 100)
		assert.InDelta(t, 1000, counts["127.0.0.1:8082"], 100)
	})

	t.Run("equal weights", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		wrr := NewWeightedRoundRobin(endpoints)

		counts := make(map[string]int)
		for i := 0; i < 3000; i++ {
			ep, err := wrr.Next()
			assert.NoError(t, err)
			counts[ep.Addr]++
		}

		for _, count := range counts {
			assert.InDelta(t, 1000, count, 50)
		}
	})

	t.Run("zero weight endpoints", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 0},
			{Addr: "127.0.0.1:8081", Weight: 5},
		}

		wrr := NewWeightedRoundRobin(endpoints)

		counts := make(map[string]int)
		for i := 0; i < 100; i++ {
			ep, err := wrr.Next()
			assert.NoError(t, err)
			counts[ep.Addr]++
		}

		assert.Greater(t, counts["127.0.0.1:8081"], 0)
	})

	t.Run("no available endpoints", func(t *testing.T) {
		wrr := NewWeightedRoundRobin(nil)
		ep, err := wrr.Next()
		assert.Error(t, err)
		assert.Equal(t, ErrNoAvailableEndpoint, err)
		assert.Nil(t, ep)
	})

	t.Run("single endpoint with weight", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 10},
		}

		wrr := NewWeightedRoundRobin(endpoints)

		for i := 0; i < 100; i++ {
			ep, err := wrr.Next()
			assert.NoError(t, err)
			assert.Equal(t, "127.0.0.1:8080", ep.Addr)
		}
	})
}

func TestWeightedRoundRobin_UpdateEndpoints(t *testing.T) {
	t.Run("update weights", func(t *testing.T) {
		wrr := NewWeightedRoundRobin([]Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		})

		newEndpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 5},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		wrr.UpdateEndpoints(newEndpoints)

		counts := make(map[string]int)
		for i := 0; i < 600; i++ {
			ep, err := wrr.Next()
			assert.NoError(t, err)
			counts[ep.Addr]++
		}

		assert.InDelta(t, 500, counts["127.0.0.1:8080"], 50)
		assert.InDelta(t, 100, counts["127.0.0.1:8081"], 50)
	})

	t.Run("update with different endpoints", func(t *testing.T) {
		wrr := NewWeightedRoundRobin([]Endpoint{
			{Addr: "old:8080", Weight: 1},
		})

		wrr.UpdateEndpoints([]Endpoint{
			{Addr: "new:9090", Weight: 2},
			{Addr: "new:9091", Weight: 1},
		})

		ep, err := wrr.Next()
		assert.NoError(t, err)
		assert.Contains(t, []string{"new:9090", "new:9091"}, ep.Addr)
	})
}

func TestWeightedRoundRobin_Concurrent(t *testing.T) {
	t.Run("concurrent next calls", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 3},
			{Addr: "127.0.0.1:8081", Weight: 2},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		wrr := NewWeightedRoundRobin(endpoints)

		var wg sync.WaitGroup
		results := make(chan string, 6000)

		for i := 0; i < 6000; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ep, err := wrr.Next()
				if err == nil {
					results <- ep.Addr
				}
			}()
		}

		wg.Wait()
		close(results)

		counts := make(map[string]int)
		for addr := range results {
			counts[addr]++
		}

		assert.Equal(t, 3, len(counts))
		assert.InDelta(t, 3000, counts["127.0.0.1:8080"], 200)
		assert.InDelta(t, 2000, counts["127.0.0.1:8081"], 200)
		assert.InDelta(t, 1000, counts["127.0.0.1:8082"], 200)
	})

	t.Run("concurrent update and next", func(t *testing.T) {
		wrr := NewWeightedRoundRobin([]Endpoint{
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
					wrr.UpdateEndpoints([]Endpoint{
						{Addr: "127.0.0.1:8080", Weight: 3},
						{Addr: "127.0.0.1:8081", Weight: 2},
					})
				}
			}
		}()

		for i := 0; i < 1000; i++ {
			ep, err := wrr.Next()
			if err == nil {
				assert.NotEmpty(t, ep.Addr)
			}
		}

		close(stop)
		wg.Wait()
	})
}

func TestGCD(t *testing.T) {
	tests := []struct {
		name     string
		a, b     int
		expected int
	}{
		{"gcd of 12 and 8", 12, 8, 4},
		{"gcd of 10 and 5", 10, 5, 5},
		{"gcd of 7 and 3", 7, 3, 1},
		{"gcd of 0 and 5", 0, 5, 5},
		{"gcd of 5 and 0", 5, 0, 5},
		{"gcd of 0 and 0", 0, 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, gcd(tt.a, tt.b))
		})
	}
}
