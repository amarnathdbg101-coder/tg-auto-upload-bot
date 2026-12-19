package tgx

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/amarnathdbg101-coder/gox/botx"
)

type tgUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgDocument struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
}

type tgVideo struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
}

type tgPhotoSize struct {
	FileID string `json:"file_id"`
}

type tgMessage struct {
	MessageID int64         `json:"message_id"`
	From      *tgUser       `json:"from"`
	Chat      tgChat        `json:"chat"`
	Text      string        `json:"text"`
	Caption   string        `json:"caption"`
	Document  *tgDocument   `json:"document"`
	Video     *tgVideo      `json:"video"`
	Photo     []tgPhotoSize `json:"photo"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgChatJoinRequest struct {
	Chat tgChat `json:"chat"`
	From tgUser `json:"from"`
}

type tgUpdate struct {
	UpdateID        int64              `json:"update_id"`
	Message         *tgMessage         `json:"message"`
	CallbackQuery   *tgCallbackQuery   `json:"callback_query"`
	ChatJoinRequest *tgChatJoinRequest `json:"chat_join_request"`
}

// Poll Telegram getUpdates API se long-polling karke har update ko botx.Bot me dispatch karta hai.
// ctx cancel hone par cleanly exit hota hai.
func (c *Client) Poll(ctx context.Context, bot *botx.Bot, logger ...*slog.Logger) error {
	if bot == nil {
		return errors.New("tgx: bot cannot be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	log := slog.Default()
	if len(logger) > 0 && logger[0] != nil {
		log = logger[0]
	}

	var offset int64
	for {
		if ctx.Err() != nil {
			return nil
		}

		payload := map[string]any{
			"offset":          offset,
			"timeout":         25,
			"allowed_updates": []string{"message", "callback_query", "chat_join_request"},
		}
		var updates []tgUpdate
		// getUpdates par pacer bypass karte hain kyunki yeh polling read call hai
		err := c.callJSON(ctx, 0, "getUpdates", payload, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Error("tgx poll error", "err", err)
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			continue
		}

		for _, u := range updates {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			if upd, ok := c.toBotxUpdate(u); ok {
				if err := bot.Handle(ctx, upd); err != nil {
					log.Error("tgx handle update failed", "update_id", u.UpdateID, "err", err)
				}
			}
		}
	}
}

// WebhookHandler ek secure net/http Handler return karta hai jo X-Telegram-Bot-Api-Secret-Token
// ko constant-time me verify karke update ko botx.Bot me dispatch karta hai.
func (c *Client) WebhookHandler(bot *botx.Bot, secretToken string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if secretToken != "" {
			got := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
			if subtle.ConstantTimeCompare([]byte(got), []byte(secretToken)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB DoS protection
		var u tgUpdate
		if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		if upd, ok := c.toBotxUpdate(u); ok {
			_ = bot.Handle(r.Context(), upd)
		}
		w.WriteHeader(http.StatusOK)
	})
}

func (c *Client) toBotxUpdate(u tgUpdate) (botx.Update, bool) {
	if u.ChatJoinRequest != nil {
		chatID := u.ChatJoinRequest.Chat.ID
		userID := u.ChatJoinRequest.From.ID
		return botx.Update{
			UpdateID:      u.UpdateID,
			ChatID:        chatID,
			UserID:        userID,
			Username:      u.ChatJoinRequest.From.Username,
			IsJoinRequest: true,
			Meta: map[string]any{
				"channel_id": chatID,
			},
		}, true
	}

	if u.CallbackQuery != nil {
		var chatID, msgID int64
		if u.CallbackQuery.Message != nil {
			chatID = u.CallbackQuery.Message.Chat.ID
			msgID = u.CallbackQuery.Message.MessageID
		}
		cbID := u.CallbackQuery.ID
		return botx.Update{
			UpdateID:     u.UpdateID,
			ChatID:       chatID,
			UserID:       u.CallbackQuery.From.ID,
			Username:     u.CallbackQuery.From.Username,
			CallbackData: u.CallbackQuery.Data,
			IsCallback:   true,
			ReplyFunc: func(ctx context.Context, text string) error {
				_ = c.AnswerCallback(ctx, cbID, "", false)
				if chatID != 0 {
					_, err := c.SendMessage(ctx, chatID, text)
					return err
				}
				return nil
			},
			Meta: map[string]any{
				"callback_query_id": cbID,
				"message_id":        msgID,
			},
		}, true
	}

	if u.Message != nil {
		var userID int64
		var username string
		if u.Message.From != nil {
			userID = u.Message.From.ID
			username = u.Message.From.Username
		}
		chatID := u.Message.Chat.ID
		text := u.Message.Text
		if text == "" {
			text = u.Message.Caption
		}
		meta := map[string]any{"message_id": u.Message.MessageID}
		if u.Message.Document != nil {
			meta["file_id"] = u.Message.Document.FileID
			meta["file_type"] = "pdf"
			meta["file_name"] = u.Message.Document.FileName
		} else if u.Message.Video != nil {
			meta["file_id"] = u.Message.Video.FileID
			meta["file_type"] = "video"
			meta["file_name"] = u.Message.Video.FileName
		} else if len(u.Message.Photo) > 0 {
			// Last element sabse high-resolution photo hota hai
			meta["file_id"] = u.Message.Photo[len(u.Message.Photo)-1].FileID
			meta["file_type"] = "photo"
		}
		return botx.Update{
			UpdateID: u.UpdateID,
			ChatID:   chatID,
			UserID:   userID,
			Username: username,
			Text:     text,
			ReplyFunc: func(ctx context.Context, replyText string) error {
				_, err := c.SendMessage(ctx, chatID, replyText)
				return err
			},
			Meta: meta,
		}, true
	}

	return botx.Update{}, false
}
