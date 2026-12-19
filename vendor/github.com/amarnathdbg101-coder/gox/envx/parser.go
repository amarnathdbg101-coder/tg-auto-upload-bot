package envx

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// Parse ek io.Reader (jaise .env file ya strings.Reader) ko stream karke key-value map banata hai.
// Yeh Windows (\r\n), Linux (\n), quotes, multiline values, aur inline comments ko safely handle karta hai.
func Parse(r io.Reader) (map[string]string, error) {
	result := make(map[string]string)
	reader := bufio.NewReader(r)

	lineNum := 0
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("envx: read error at line %d: %w", lineNum+1, err)
		}
		if len(line) == 0 && err == io.EOF {
			break
		}
		lineNum++

		// First line par agar UTF-8 BOM (Windows editors) ho toh hata dein.
		if lineNum == 1 {
			line = strings.TrimPrefix(line, "\xef\xbb\xbf")
		}

		// Sirf line endings (\r\n ya \n) hatayein taaki multiline quotes ke trailing spaces safe rahein.
		rawLine := strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if err == io.EOF {
				break
			}
			continue
		}

		// Optional "export" prefix handle karein (space ya tab dono ke saath, e.g., export PORT=8080).
		if strings.HasPrefix(trimmed, "export") && len(trimmed) > 6 && unicode.IsSpace(rune(trimmed[6])) {
			rawLine = strings.TrimLeftFunc(strings.TrimPrefix(strings.TrimLeftFunc(rawLine, unicode.IsSpace), "export"), unicode.IsSpace)
		}

		// strings.Cut sirf pehle '=' par split karta hai, isliye URL/base64 ke '=' safe rehte hain.
		rawKey, rawVal, ok := strings.Cut(rawLine, "=")
		if !ok {
			return nil, fmt.Errorf("envx: line %d missing '=': %q", lineNum, trimmed)
		}

		key := strings.TrimSpace(rawKey)
		if key == "" || strings.ContainsFunc(key, unicode.IsSpace) {
			return nil, fmt.Errorf("envx: line %d has invalid key %q", lineNum, key)
		}

		// Value parse karein (multiline quotes ke liye reader pass karte hain).
		val, consumedLines, parseErr := parseValue(rawVal, reader, err == io.EOF)
		lineNum += consumedLines
		if parseErr != nil {
			return nil, fmt.Errorf("envx: line %d key %q: %w", lineNum, key, parseErr)
		}

		result[key] = val

		if err == io.EOF {
			break
		}
	}

	return result, nil
}

// parseValue single-quoted, double-quoted (multiline + escapes), aur unquoted values ko parse karta hai.
func parseValue(raw string, reader *bufio.Reader, atEOF bool) (string, int, error) {
	val := strings.TrimLeftFunc(raw, unicode.IsSpace)
	if val == "" {
		return "", 0, nil
	}

	quote := val[0]
	if quote == '\'' || quote == '"' {
		return parseQuotedValue(val[1:], quote, reader, atEOF)
	}

	// Unquoted value: inline comment (# preceded by whitespace) strip karein.
	for i := 0; i < len(val); i++ {
		if val[i] == '#' && (i == 0 || unicode.IsSpace(rune(val[i-1]))) {
			val = val[:i]
			break
		}
	}
	return strings.TrimSpace(val), 0, nil
}

// parseQuotedValue opening quote ke baad ka content read karta hai, zaroorat padne par agli lines bhi.
func parseQuotedValue(rest string, quote byte, reader *bufio.Reader, atEOF bool) (string, int, error) {
	// Fast-path: agar same line par closing quote hai aur koi escape (\) nahi hai, toh zero-allocation slice return karein.
	if endIdx := strings.IndexByte(rest, quote); endIdx >= 0 {
		segment := rest[:endIdx]
		if quote == '\'' || strings.IndexByte(segment, '\\') < 0 {
			trailing := strings.TrimSpace(rest[endIdx+1:])
			if trailing != "" && !strings.HasPrefix(trailing, "#") {
				return "", 0, fmt.Errorf("unexpected characters after closing quote: %q", trailing)
			}
			return segment, 0, nil
		}
	}

	var sb strings.Builder
	consumedLines := 0
	current := rest

	for {
		i := 0
		for i < len(current) {
			ch := current[i]

			// Double quotes me escape sequences handle karein.
			if quote == '"' && ch == '\\' && i+1 < len(current) {
				next := current[i+1]
				switch next {
				case 'n':
					sb.WriteByte('\n')
				case 'r':
					sb.WriteByte('\r')
				case 't':
					sb.WriteByte('\t')
				case '"', '\\', '#':
					sb.WriteByte(next)
				default:
					sb.WriteByte('\\')
					sb.WriteByte(next)
				}
				i += 2
				continue
			}

			if ch == quote {
				// Closing quote mil gaya! Iske baad sirf whitespace ya # comment allowed hai.
				trailing := strings.TrimSpace(current[i+1:])
				if trailing != "" && !strings.HasPrefix(trailing, "#") {
					return "", consumedLines, fmt.Errorf("unexpected characters after closing quote: %q", trailing)
				}
				return sb.String(), consumedLines, nil
			}

			sb.WriteByte(ch)
			i++
		}

		// Closing quote is line par nahi mila -> multiline value hai, agli line read karein.
		if atEOF {
			return "", consumedLines, fmt.Errorf("unterminated %c quote", quote)
		}

		nextLine, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", consumedLines, err
		}
		if len(nextLine) == 0 && err == io.EOF {
			return "", consumedLines, fmt.Errorf("unterminated %c quote", quote)
		}

		sb.WriteByte('\n')
		consumedLines++
		current = strings.TrimRight(nextLine, "\r\n")
		if err == io.EOF {
			atEOF = true
		}
	}
}
