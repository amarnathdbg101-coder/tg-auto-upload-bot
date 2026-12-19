package botx

import (
	"context"
	"strings"
)

// Update kisi bhi platform (Telegram, Discord, WhatsApp, CLI) se aane wala unified bot event hai.
type Update struct {
	UpdateID      int64
	ChatID        int64
	UserID        int64
	Username      string
	Text          string
	CallbackData  string
	IsCallback    bool
	IsJoinRequest bool
	ReplyFunc     func(ctx context.Context, text string) error
	Meta          map[string]any
}

// Handler kisi bot command, callback button, ya conversation state ko handle karta hai.
type Handler func(ctx context.Context, c *Ctx) error

// Middleware bot handlers ke aage-peeche logic (logging, auth, rate-limit, recover) wrap karta hai.
type Middleware func(Handler) Handler

// Ctx har incoming update ke saath handler ko milta hai — args, state, aur reply helpers ke saath.
type Ctx struct {
	Update   Update
	Command  string
	RawArgs  string
	args     []string
	argsInit bool
	sessions *SessionStore
}

// Args command ke baad wale whitespace-separated arguments return karta hai (e.g. "/pay 100 INR" -> ["100", "INR"]).
func (c *Ctx) Args() []string {
	if !c.argsInit {
		if c.RawArgs != "" {
			c.args = strings.Fields(c.RawArgs)
		}
		c.argsInit = true
	}
	return c.args
}

// Arg index i wala argument return karta hai (out of range hone par "").
func (c *Ctx) Arg(i int) string {
	args := c.Args()
	if i < 0 || i >= len(args) {
		return ""
	}
	return args[i]
}

// Reply user ko seedha message bhejta hai (agar Update.ReplyFunc set ho).
func (c *Ctx) Reply(ctx context.Context, text string) error {
	if c.Update.ReplyFunc == nil {
		return nil
	}
	return c.Update.ReplyFunc(ctx, text)
}

// State current user ki active conversation state return karta hai (e.g. "awaiting_email").
func (c *Ctx) State() string {
	if c.sessions == nil {
		return ""
	}
	st, _ := c.sessions.Get(c.Update.ChatID, c.Update.UserID)
	return st.Step
}

// SetState user ko next conversation step par move karta hai with optional temporary data.
func (c *Ctx) SetState(step string, data map[string]any) {
	if c.sessions == nil {
		return
	}
	c.sessions.Set(c.Update.ChatID, c.Update.UserID, step, data)
}

// StateData current conversation session ka temporary key-value data return karta hai.
func (c *Ctx) StateData() map[string]any {
	if c.sessions == nil {
		return nil
	}
	st, ok := c.sessions.Get(c.Update.ChatID, c.Update.UserID)
	if !ok {
		return nil
	}
	return st.Data
}

// ClearState user ki conversation state reset karta hai (flow complete ya cancel hone par).
func (c *Ctx) ClearState() {
	if c.sessions == nil {
		return
	}
	c.sessions.Clear(c.Update.ChatID, c.Update.UserID)
}
