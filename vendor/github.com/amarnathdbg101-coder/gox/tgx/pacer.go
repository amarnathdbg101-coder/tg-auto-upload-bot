package tgx

import (
	"context"
	"sync"
	"time"
)

// ratePacer Telegram ke rate limits (~30 msg/sec global, ~1 msg/sec per chat) ko respect karta hai
// taaki bulk broadcasts par 429 ya bot ban na ho.
type ratePacer struct {
	mu          sync.Mutex
	globalInterval time.Duration
	chatInterval   time.Duration
	lastGlobal  time.Time
	lastChat    map[int64]time.Time
	lastCleanup time.Time
}

func newRatePacer(globalRPS int, perChatInterval time.Duration) *ratePacer {
	if globalRPS <= 0 {
		globalRPS = 25 // Safe margin under Telegram's 30 msg/s limit
	}
	if perChatInterval <= 0 {
		perChatInterval = time.Second
	}
	return &ratePacer{
		globalInterval: time.Second / time.Duration(globalRPS),
		chatInterval:   perChatInterval,
		lastChat:       make(map[int64]time.Time),
		lastCleanup:    time.Now(),
	}
}

func (p *ratePacer) Wait(ctx context.Context, chatID int64) error {
	for {
		now := time.Now()
		p.mu.Lock()

		if now.Sub(p.lastCleanup) >= 5*time.Minute {
			checked := 0
			for id, t := range p.lastChat {
				if now.Sub(t) >= 5*time.Minute {
					delete(p.lastChat, id)
				}
				checked++
				if checked >= 64 {
					break
				}
			}
			p.lastCleanup = now
		}

		var wait time.Duration
		if nextG := p.lastGlobal.Add(p.globalInterval); nextG.After(now) {
			wait = nextG.Sub(now)
		}
		if chatID != 0 {
			if lastC, ok := p.lastChat[chatID]; ok {
				if nextC := lastC.Add(p.chatInterval); nextC.After(now) {
					if cw := nextC.Sub(now); cw > wait {
						wait = cw
					}
				}
			}
		}

		if wait <= 0 {
			p.lastGlobal = now
			if chatID != 0 {
				p.lastChat[chatID] = now
			}
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
