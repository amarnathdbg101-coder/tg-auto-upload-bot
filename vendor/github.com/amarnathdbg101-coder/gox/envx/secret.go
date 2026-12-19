package envx

import (
	"encoding/json"
	"log/slog"
)

const redactedText = "[REDACTED]"

// Secret ek leak-proof wrapper hai passwords, API keys, aur tokens ke liye.
// Isme value unexported hai taaki koi galti se string(secret) cast karke leak na kar sake.
type Secret struct {
	value string
}

// NewSecret ek naya Secret instance banata hai.
func NewSecret(val string) Secret {
	return Secret{value: val}
}

// Reveal actual secret value return karta hai.
// Ise sirf tab call karein jab aapko real value chahiye (e.g. sql.Open ya HTTP header).
func (s Secret) Reveal() string {
	return s.value
}

// IsEmpty check karta hai ki secret blank hai ya nahi, bina value expose kiye.
func (s Secret) IsEmpty() bool {
	return s.value == ""
}

// String fmt.Stringer implement karta hai taaki fmt.Println me secret kabhi print na ho.
func (s Secret) String() string {
	return redactedText
}

// GoString fmt.GoStringer implement karta hai taaki %#v format me bhi secret masked rahe.
func (s Secret) GoString() string {
	return redactedText
}

// LogValue slog.LogValuer implement karta hai taaki structured logs me secret leak na ho.
func (s Secret) LogValue() slog.Value {
	return slog.StringValue(redactedText)
}

// MarshalText encoding.TextMarshaler implement karta hai.
func (s Secret) MarshalText() ([]byte, error) {
	return []byte(redactedText), nil
}

// UnmarshalText encoding.TextUnmarshaler implement karta hai.
func (s *Secret) UnmarshalText(text []byte) error {
	s.value = string(text)
	return nil
}

// MarshalJSON json.Marshaler implement karta hai taaki JSON response me secret leak na ho.
func (s Secret) MarshalJSON() ([]byte, error) {
	return []byte(`"` + redactedText + `"`), nil
}

// UnmarshalJSON json.Unmarshaler implement karta hai.
func (s *Secret) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return err
	}
	s.value = str
	return nil
}
