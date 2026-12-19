# `botx` — Fast, Zero-Dependency Bot Engine, Router & FSM

A lightweight, platform-agnostic bot core for **Telegram, Discord, WhatsApp, or CLI bots**.  
Handles command routing, inline button callbacks, multi-step conversations (FSM), anti-spam rate limiting, and webhook deduplication — **zero external dependencies**.

---

## The Problem

1. **Messy `if/else` Routing:** Writing `if text == "/start"` and `strings.HasPrefix(cb, "buy:")` becomes unmaintainable fast.
2. **Multi-Step Forms (FSM):** Tracking where each user is in a conversation (e.g. "Enter Name" -> "Enter Email") often leaks memory when users abandon chats.
3. **Duplicate Webhooks & Spam:** Telegram retries webhooks if your server is slow, causing double orders; and spam users can flood your bot.

## The Solution

- **$O(1)$ Command & Longest-Prefix Callback Router:** Handles `/start`, `/start@MyBot`, `/pay 100 INR`, and `buy:pro:42`.
- **TTL-Bounded FSM (`SessionStore`):** Automatically expires abandoned user states without memory leaks.
- **Built-in Bot Middlewares:** `Recover`, `Logger`, `Deduplicate` ($O(1)$ `UpdateID` check), `RateLimit` (per-user Token Bucket), and `AdminOnly`.

---

## Quick Start

```go
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/amarnathdbg101-coder/gox/botx"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	bot := botx.New(botx.WithLogger(logger), botx.WithSessionTTL(15*time.Minute))

	// Global middlewares: panic shield + webhook deduplication + per-user anti-spam
	bot.Use(
		botx.Recover(logger),
		botx.Deduplicate(5*time.Minute),
		botx.RateLimit(2, 5),
	)

	// 1. Slash command with arguments (/pay 100 INR)
	bot.Command("pay", func(ctx context.Context, c *botx.Ctx) error {
		amount := c.Arg(0)
		return c.Reply(ctx, "Processing payment: "+amount)
	})

	// 2. Multi-step FSM conversation
	bot.Command("register", func(ctx context.Context, c *botx.Ctx) error {
		c.SetState("awaiting_email", nil)
		return c.Reply(ctx, "Please enter your email:")
	})
	bot.State("awaiting_email", func(ctx context.Context, c *botx.Ctx) error {
		email := c.Update.Text
		c.ClearState()
		return c.Reply(ctx, "Registered with "+email)
	})

	// 3. Inline button callback (prefix match)
	bot.Callback("buy:", func(ctx context.Context, c *botx.Ctx) error {
		return c.Reply(ctx, "Selected item: "+c.Update.CallbackData)
	})

	// 4. Admin-only command
	bot.Command("stats", func(ctx context.Context, c *botx.Ctx) error {
		return c.Reply(ctx, "All systems operational")
	}, botx.AdminOnly(123456789))
}
```
