package loadbalancer

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewRoundRobin(t *testing.T) {
	t.Run("create with endpoints", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		rr := NewRoundRobin(endpoints)
		assert.NotNil(t, rr)
		assert.Equal(t, 3, len(rr.GetEndpoints()))
	})

	t.Run("create with empty endpoints", func(t *testing.T) {
		rr := NewRoundRobin(nil)
		assert.NotNil(t, rr)
		assert.Equal(t, 0, len(rr.GetEndpoints()))
	})
}

func TestRoundRobin_Next(t *testing.T) {
	t.Run("sequential selection", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		rr := NewRoundRobin(endpoints)

		ep1, err := rr.Next()
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8080", ep1.Addr)

		ep2, err := rr.Next()
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8081", ep2.Addr)

		ep3, err := rr.Next()
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8082", ep3.Addr)

		ep4, err := rr.Next()
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8080", ep4.Addr)
	})

	t.Run("no available endpoints", func(t *testing.T) {
		rr := NewRoundRobin(nil)
		ep, err := rr.Next()
		assert.Error(t, err)
		assert.Equal(t, ErrNoAvailableEndpoint, err)
		assert.Nil(t, ep)
	})

	t.Run("single endpoint", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
		}

		rr := NewRoundRobin(endpoints)

		for i := 0; i < 10; i++ {
			ep, err := rr.Next()
			assert.NoError(t, err)
			assert.Equal(t, "127.0.0.1:8080", ep.Addr)
		}
	})
}

func TestRoundRobin_UpdateEndpoints(t *testing.T) {
	t.Run("update endpoints", func(t *testing.T) {
		rr := NewRoundRobin([]Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
		})

		newEndpoints := []Endpoint{
			{Addr: "127.0.0.1:9090", Weight: 1},
			{Addr: "127.0.0.1:9091", Weight: 1},
		}

		rr.UpdateEndpoints(newEndpoints)
		assert.Equal(t, 2, len(rr.GetEndpoints()))

		ep, err := rr.Next()
		assert.NoError(t, err)
		assert.Equal(t, "127.0.0.1:9090", ep.Addr)
	})

	t.Run("update to empty", func(t *testing.T) {
		rr := NewRoundRobin([]Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
		})

		rr.UpdateEndpoints(nil)
		ep, err := rr.Next()
		assert.Error(t, err)
		assert.Equal(t, ErrNoAvailableEndpoint, err)
		assert.Nil(t, ep)
	})
}

func TestRoundRobin_Concurrent(t *testing.T) {
	t.Run("concurrent next calls", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
			{Addr: "127.0.0.1:8082", Weight: 1},
		}

		rr := NewRoundRobin(endpoints)

		var wg sync.WaitGroup
		results := make(chan string, 1000)

		for i := 0; i < 1000; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ep, err := rr.Next()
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
		for _, count := range counts {
			assert.InDelta(t, 333, count, 50)
		}
	})

	t.Run("concurrent update and next", func(t *testing.T) {
		rr := NewRoundRobin([]Endpoint{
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
					rr.UpdateEndpoints([]Endpoint{
						{Addr: "127.0.0.1:8080", Weight: 1},
						{Addr: "127.0.0.1:8081", Weight: 1},
					})
				}
			}
		}()

		for i := 0; i < 1000; i++ {
			ep, err := rr.Next()
			if err == nil {
				assert.NotEmpty(t, ep.Addr)
			}
		}

		close(stop)
		wg.Wait()
	})
}

func TestRoundRobin_GetEndpoints(t *testing.T) {
	t.Run("get endpoints returns copy", func(t *testing.T) {
		endpoints := []Endpoint{
			{Addr: "127.0.0.1:8080", Weight: 1},
			{Addr: "127.0.0.1:8081", Weight: 1},
		}

		rr := NewRoundRobin(endpoints)
		got := rr.GetEndpoints()

		assert.Equal(t, len(endpoints), len(got))
		got[0].Addr = "modified"

		got2 := rr.GetEndpoints()
		assert.Equal(t, "127.0.0.1:8080", got2[0].Addr)
	})
}
