package botx

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"
)

type prefixRoute struct {
	prefix  string
	handler Handler
}

// BotOption Bot configuration customize karta hai.
type BotOption func(*Bot)

// WithSessionTTL user conversation state (FSM) ki expiry duration set karta hai (default: 15m).
func WithSessionTTL(d time.Duration) BotOption {
	return func(b *Bot) {
		if d > 0 {
			b.sessions = NewSessionStore(d)
		}
	}
}

// WithLogger custom slog.Logger set karta hai.
func WithLogger(l *slog.Logger) BotOption {
	return func(b *Bot) {
		if l != nil {
			b.logger = l
		}
	}
}

// Bot ek platform-agnostic, fast command/callback/FSM router engine hai.
type Bot struct {
	logger   *slog.Logger
	sessions *SessionStore

	middlewares   []Middleware
	entry         Handler
	commands      map[string]Handler
	callbacks     map[string]Handler
	cbPrefixes    []prefixRoute
	states        map[string]Handler
	onText        Handler
	onUnknown     Handler
	onJoinRequest Handler
}

// New ek naya Bot router banata hai.
func New(opts ...BotOption) *Bot {
	b := &Bot{
		logger:    slog.Default(),
		sessions:  NewSessionStore(15 * time.Minute),
		commands:  make(map[string]Handler),
		callbacks: make(map[string]Handler),
		states:    make(map[string]Handler),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	b.entry = b.dispatch
	return b
}

// Use global middlewares register karta hai (left-to-right order me chalte hain).
func (b *Bot) Use(mws ...Middleware) {
	for _, mw := range mws {
		if mw != nil {
			b.middlewares = append(b.middlewares, mw)
		}
	}
	b.entry = wrapHandler(b.dispatch, b.middlewares...)
}

// Command "/start" ya "start" command ke liye O(1) route register karta hai.
func (b *Bot) Command(name string, h Handler, mws ...Middleware) {
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	if name == "" || h == nil {
		return
	}
	b.commands[name] = wrapHandler(h, mws...)
}

// Callback inline button data ke liye exact ya prefix ("buy:") route register karta hai.
// Agar pattern ":" par khatam hota hai toh prefix match hota hai (longest prefix first).
func (b *Bot) Callback(pattern string, h Handler, mws ...Middleware) {
	if pattern == "" || h == nil {
		return
	}
	wrapped := wrapHandler(h, mws...)
	if strings.HasSuffix(pattern, ":") {
		b.cbPrefixes = append(b.cbPrefixes, prefixRoute{prefix: pattern, handler: wrapped})
		// Longest prefix first taaki "buy:pro:" pehle match ho "buy:" se
		sort.SliceStable(b.cbPrefixes, func(i, j int) bool {
			return len(b.cbPrefixes[i].prefix) > len(b.cbPrefixes[j].prefix)
		})
		return
	}
	b.callbacks[pattern] = wrapped
}

// State kisi multi-step conversation state (e.g. "awaiting_email") ke liye handler register karta hai.
func (b *Bot) State(step string, h Handler, mws ...Middleware) {
	if step == "" || h == nil {
		return
	}
	b.states[step] = wrapHandler(h, mws...)
}

// OnText normal text messages ke liye fallback handler set karta hai (jab koi command ya state active na ho).
func (b *Bot) OnText(h Handler, mws ...Middleware) {
	if h != nil {
		b.onText = wrapHandler(h, mws...)
	}
}

// OnUnknown unknown slash commands (e.g. "/xyz") ke liye handler set karta hai.
func (b *Bot) OnUnknown(h Handler, mws ...Middleware) {
	if h != nil {
		b.onUnknown = wrapHandler(h, mws...)
	}
}

// OnJoinRequest channel/group join requests (creates_join_request=true) ke liye handler set karta hai.
func (b *Bot) OnJoinRequest(h Handler, mws ...Middleware) {
	if h != nil {
		b.onJoinRequest = wrapHandler(h, mws...)
	}
}

// Handle ek incoming Update ko middlewares -> command/callback/FSM state -> handler me dispatch karta hai.
func (b *Bot) Handle(ctx context.Context, upd Update) error {
	if ctx == nil {
		ctx = context.Background()
	}

	c := &Ctx{
		Update:   upd,
		sessions: b.sessions,
	}

	if !upd.IsCallback {
		trimmed := strings.TrimLeft(upd.Text, " \t\r\n")
		if strings.HasPrefix(trimmed, "/") {
			c.Command, c.RawArgs = parseCommand(trimmed)
		}
	}

	return b.entry(ctx, c)
}

func (b *Bot) dispatch(ctx context.Context, c *Ctx) error {
	// 0. Private channel/group join request (anti-piracy gatekeeper)
	if c.Update.IsJoinRequest {
		if b.onJoinRequest != nil {
			return b.onJoinRequest(ctx, c)
		}
		return nil
	}

	// 1. Inline button callbacks
	if c.Update.IsCallback {
		if h, ok := b.callbacks[c.Update.CallbackData]; ok {
			return h(ctx, c)
		}
		for _, pr := range b.cbPrefixes {
			if strings.HasPrefix(c.Update.CallbackData, pr.prefix) {
				return pr.handler(ctx, c)
			}
		}
		return nil
	}

	// 2. Slash commands (/start, /pay 100)
	if c.Command != "" {
		if h, ok := b.commands[c.Command]; ok {
			return h(ctx, c)
		}
		if b.onUnknown != nil {
			return b.onUnknown(ctx, c)
		}
		return nil
	}

	// 3. Active FSM conversation state
	if step := c.State(); step != "" {
		if h, ok := b.states[step]; ok {
			return h(ctx, c)
		}
	}

	// 4. Plain text fallback
	if b.onText != nil {
		return b.onText(ctx, c)
	}
	return nil
}

func wrapHandler(h Handler, mws ...Middleware) Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

func parseCommand(text string) (cmd, rawArgs string) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(text), "/")
	head, rest, _ := strings.Cut(trimmed, " ")
	// Telegram group commands like "/start@MyBot" -> "start"
	cmdName, _, _ := strings.Cut(head, "@")
	return strings.ToLower(cmdName), strings.TrimSpace(rest)
}
