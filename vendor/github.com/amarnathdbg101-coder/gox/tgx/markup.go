package tgx

import "strings"

// InlineButton Telegram inline keyboard ke ek button ko represent karta hai.
type InlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	URL          string `json:"url,omitempty"`
}

// InlineKeyboard Telegram inline_keyboard markup payload hai.
type InlineKeyboard struct {
	Rows [][]InlineButton `json:"inline_keyboard"`
}

// Keyboard ek ya zyada button rows se InlineKeyboard banata hai.
func Keyboard(rows ...[]InlineButton) *InlineKeyboard {
	return &InlineKeyboard{Rows: rows}
}

// Row ek horizontal button row banata hai.
func Row(buttons ...InlineButton) []InlineButton {
	return buttons
}

// Btn callback_data wala inline button banata hai.
func Btn(text, callbackData string) InlineButton {
	return InlineButton{Text: text, CallbackData: callbackData}
}

// URLBtn external link open karne wala inline button banata hai.
func URLBtn(text, url string) InlineButton {
	return InlineButton{Text: text, URL: url}
}

var htmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
)

// EscapeHTML user-supplied text ko Telegram HTML parse_mode ke liye safely escape karta hai.
func EscapeHTML(s string) string {
	return htmlEscaper.Replace(s)
}
