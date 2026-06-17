package logs

import (
	"context"
	"sort"
	"sync"

	"github.com/lightmesh/lightmesh/pkg/observability/logs/sources"
)

type Aggregator struct {
	sources []sources.LogSource
}

func NewAggregator(sources ...sources.LogSource) *Aggregator {
	return &Aggregator{
		sources: sources,
	}
}

func (a *Aggregator) AddSource(source sources.LogSource) {
	a.sources = append(a.sources, source)
}

func (a *Aggregator) Fetch(ctx context.Context, opts sources.FetchOptions) (LogEntries, error) {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allLogs LogEntries
		errors  []error
	)

	for _, src := range a.sources {
		wg.Add(1)
		go func(src sources.LogSource) {
			defer wg.Done()

			entries, err := src.Fetch(ctx, opts)
			if err != nil {
				mu.Lock()
				errors = append(errors, err)
				mu.Unlock()
				return
			}

			mu.Lock()
			allLogs = append(allLogs, entries...)
			mu.Unlock()
		}(src)
	}

	wg.Wait()

	sort.Sort(allLogs)

	return allLogs, nil
}

func (a *Aggregator) Stream(ctx context.Context, opts sources.FetchOptions) (<-chan *LogEntry, error) {
	out := make(chan *LogEntry, 100)

	var wg sync.WaitGroup

	for _, src := range a.sources {
		wg.Add(1)
		go func(src sources.LogSource) {
			defer wg.Done()

			stream, err := src.Stream(ctx, opts)
			if err != nil {
				return
			}

			for entry := range stream {
				select {
				case <-ctx.Done():
					return
				case out <- entry:
				}
			}
		}(src)
	}

	go func() {
		wg.Wait()
		close(out)
	}()

	return out, nil
}

func (a *Aggregator) Sources() []sources.LogSource {
	return a.sources
}
