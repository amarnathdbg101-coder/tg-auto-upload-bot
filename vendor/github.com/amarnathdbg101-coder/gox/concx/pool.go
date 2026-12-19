package concx

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// PanicError tab return hota hai jab kisi worker goroutine ke andar panic recover hota hai.
type PanicError struct {
	Value any
	Stack []byte
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("concx: worker panicked: %v", e.Value)
}

// Map slice ke har item par fn(ctx, item) ko bounded workers ke saath parallel run karta hai
// aur results ko EXACT original order me return karta hai.
// DSA/DAA: Yeh channel ke bajaye lock-free atomic.Int64 work-stealing cursor + index-partitioned
// slice writes use karta hai — zero mutex contention aur zero channel lock overhead!
func Map[In any, Out any](ctx context.Context, items []In, workers int, fn func(context.Context, In) (Out, error)) ([]Out, error) {
	if fn == nil {
		return nil, errors.New("concx: map callback fn cannot be nil")
	}
	if len(items) == 0 {
		return []Out{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers > len(items) {
		workers = len(items)
	}

	if len(items) == 1 || workers == 1 {
		results := make([]Out, len(items))
		for i, item := range items {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			res, err := callSafe(ctx, item, fn)
			if err != nil {
				return nil, fmt.Errorf("concx: item %d: %w", i, err)
			}
			results[i] = res
		}
		return results, nil
	}

	results := make([]Out, len(items))
	var cursor atomic.Int64
	var errOnce sync.Once
	var firstErr error

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1) // Rule: Hamesha goroutine ke bahar wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
				idx := int(cursor.Add(1) - 1)
				if idx >= len(items) {
					return
				}

				res, err := callSafe(ctx, items[idx], fn)
				if err != nil {
					errOnce.Do(func() {
						firstErr = fmt.Errorf("concx: item %d: %w", idx, err)
						cancel()
					})
					return
				}
				results[idx] = res // Har worker alag index par likhta hai -> mutex-free!
			}
		}()
	}

	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

// ForEach slice ke har item par side-effect function parallel run karta hai with bounded workers.
func ForEach[In any](ctx context.Context, items []In, workers int, fn func(context.Context, In) error) error {
	_, err := Map(ctx, items, workers, func(c context.Context, item In) (struct{}, error) {
		return struct{}{}, fn(c, item)
	})
	return err
}

func callSafe[In any, Out any](ctx context.Context, item In, fn func(context.Context, In) (Out, error)) (out Out, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &PanicError{Value: r, Stack: debug.Stack()}
		}
	}()
	return fn(ctx, item)
}
