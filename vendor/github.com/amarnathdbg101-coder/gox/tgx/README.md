# `tgx` — Lightweight, Rate-Paced Telegram Bot API Client

A zero-external-dependency Telegram Bot API client built on `httpx` and `botx`.  
Supports **Long-Polling**, **Secure Webhooks**, **Inline Keyboards**, **PDF/Photo Uploads**, and **Automatic Rate Pacing**.

---

## The Problem

1. **Telegram `429` Bans:** Telegram limits bots to ~30 messages/sec globally and ~1 message/sec per chat. Naive broadcast loops get rate-limited or banned.
2. **Webhook Spoofing:** Without verifying `X-Telegram-Bot-Api-Secret-Token` in constant time, anyone can send fake updates to your webhook URL.
3. **HTML Breakage:** Unescaped `<`, `>`, `&` in usernames break `parse_mode=HTML` messages.

## The Solution

- **Automatic Rate Pacer:** Respects global (~25 msg/s) and per-chat (~1 msg/s) limits automatically, plus auto-retries `429 retry_after`.
- **Secure Webhook (`WebhookHandler`):** Constant-time (`crypto/subtle`) secret verification + `1MB` body limit.
- **Long-Polling (`Poll`):** Graceful `getUpdates` loop with offset tracking.
- **Seamless `botx` + `autox` Integration:** `SendDocument` uploads `autox.HTMLToPDF` bytes directly in memory (no temp files!), `SendDocumentID` / `SendVideoID` deliver cached Telegram files at zero bandwidth, and `CreateInviteLink` creates single-use private channel links with `WithProtectContent()`.

---

## Quick Start (Complete Working Telegram Bot)

```go
package main

import (
	"context"
	"os/signal"
	"syscall"

	"github.com/amarnathdbg101-coder/gox/botx"
	"github.com/amarnathdbg101-coder/gox/envx"
	"github.com/amarnathdbg101-coder/gox/tgx"
)

func main() {
	_ = envx.LoadFile()
	token := envx.Must[envx.Secret]("TELEGRAM_BOT_TOKEN")

	tg, _ := tgx.New(token.Reveal())
	bot := botx.New()

	bot.Use(botx.Recover(nil), botx.Deduplicate(0), botx.RateLimit(2, 5))

	bot.Command("start", func(ctx context.Context, c *botx.Ctx) error {
		kb := tgx.Keyboard(tgx.Row(tgx.Btn("Get Help", "help:main")))
		_, err := tg.SendMessage(ctx, c.Update.ChatID,
			"Hello <b>"+tgx.EscapeHTML(c.Update.Username)+"</b>!",
			tgx.WithHTML(), tgx.WithKeyboard(kb),
		)
		return err
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Start Long-Polling (or use tg.WebhookHandler(bot, secret) with httpx.NewServer!)
	_ = tg.Poll(ctx, bot)
}
```
