package concx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

type shutdownHook struct {
	name string
	fn   func(context.Context) error
}

// Shutdown multiple resources (HTTP server, DB pool, workers) ko LIFO (Last-In, First-Out)
// stack order me gracefully close karta hai.
type Shutdown struct {
	mu    sync.Mutex
	hooks []shutdownHook
}

// NewShutdown ek naya coordinated shutdown manager banata hai.
func NewShutdown() *Shutdown {
	return &Shutdown{}
}

// Register ek cleanup hook add karta hai. Last registered hook sabse pehle run hoga (LIFO).
func (s *Shutdown) Register(name string, fn func(context.Context) error) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks = append(s.hooks, shutdownHook{name: name, fn: fn})
}

// WaitForSignal SIGINT/SIGTERM ya ctx cancel hone ka wait karta hai, phir saare hooks timeout ke andar run karta hai.
func (s *Shutdown) WaitForSignal(ctx context.Context, timeout time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	<-sigCtx.Done()
	return s.Run(timeout)
}

// Run saare registered hooks ko reverse (LIFO) order me timeout ke saath execute karta hai.
func (s *Shutdown) Run(timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	s.mu.Lock()
	hooks := make([]shutdownHook, len(s.hooks))
	copy(hooks, s.hooks)
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var errs []error
	for i := len(hooks) - 1; i >= 0; i-- {
		h := hooks[i]
		if err := runHookSafe(ctx, h); err != nil {
			errs = append(errs, fmt.Errorf("concx: shutdown %q: %w", h.name, err))
		}
	}
	return errors.Join(errs...)
}

func runHookSafe(ctx context.Context, h shutdownHook) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &PanicError{Value: r}
		}
	}()
	return h.fn(ctx)
}
