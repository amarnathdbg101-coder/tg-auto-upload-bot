package concx

import (
	"context"
	"errors"
	"runtime/debug"
	"sync"
)

// Group panic-safe structured concurrency provide karta hai (bounded workers + context cancellation).
type Group struct {
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	sem        chan struct{}
	collectAll bool

	mu   sync.Mutex
	errs []error
}

// GroupOption Group ko customize karta hai.
type GroupOption func(*Group)

// WithLimit ek time par chalne wali max goroutines ki limit set karta hai.
func WithLimit(n int) GroupOption {
	return func(g *Group) {
		if n > 0 {
			g.sem = make(chan struct{}, n)
		}
	}
}

// WithCollectAllErrors enable karne par pehle error par baaki tasks cancel nahi hote,
// balki saari errors errors.Join se ek saath return hoti hain.
func WithCollectAllErrors() GroupOption {
	return func(g *Group) {
		g.collectAll = true
	}
}

// NewGroup ek naya concurrency Group aur uska derived context return karta hai.
func NewGroup(ctx context.Context, opts ...GroupOption) (*Group, context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	derivedCtx, cancel := context.WithCancel(ctx)
	g := &Group{
		ctx:    derivedCtx,
		cancel: cancel,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(g)
		}
	}
	return g, derivedCtx
}

// Go ek goroutine me fn execute karta hai. Agar WithLimit set hai toh slot milne par start hota hai.
// Worker ke andar panic hone par process crash nahi hota balki PanicError record hota hai.
func (g *Group) Go(fn func(ctx context.Context) error) {
	if fn == nil {
		return
	}

	g.wg.Add(1)
	go func() {
		defer g.wg.Done()

		if g.sem != nil {
			select {
			case g.sem <- struct{}{}:
				defer func() { <-g.sem }()
			case <-g.ctx.Done():
				return
			}
		}

		err := g.runSafe(fn)
		if err != nil {
			g.mu.Lock()
			g.errs = append(g.errs, err)
			g.mu.Unlock()
			if !g.collectAll {
				g.cancel()
			}
		}
	}()
}

// GoSimple executes a simple error-returning function in a worker goroutine without requiring context in its signature.
func (g *Group) GoSimple(fn func() error) {
	if fn == nil {
		return
	}
	g.Go(func(_ context.Context) error {
		return fn()
	})
}

// Wait saari launched goroutines ke complete hone ka wait karta hai aur errors return karta hai.
func (g *Group) Wait() error {
	g.wg.Wait()
	g.cancel()

	g.mu.Lock()
	defer g.mu.Unlock()
	return errors.Join(g.errs...)
}

func (g *Group) runSafe(fn func(ctx context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &PanicError{Value: r, Stack: debug.Stack()}
		}
	}()
	return fn(g.ctx)
}
