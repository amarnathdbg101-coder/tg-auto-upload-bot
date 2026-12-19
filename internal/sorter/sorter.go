package sorter

import (
	"path/filepath"
	"sort"
	"strconv"
	"unicode"
)

// NaturalLess compares two strings using natural human order (e.g. "2.mp4" < "10.mp4").
func NaturalLess(str1, str2 string) bool {
	runes1, runes2 := []rune(str1), []rune(str2)
	len1, len2 := len(runes1), len(runes2)
	idx1, idx2 := 0, 0

	for idx1 < len1 && idx2 < len2 {
		r1, r2 := runes1[idx1], runes2[idx2]

		if unicode.IsDigit(r1) && unicode.IsDigit(r2) {
			// Extract numeric chunks
			start1, start2 := idx1, idx2
			for idx1 < len1 && unicode.IsDigit(runes1[idx1]) {
				idx1++
			}
			for idx2 < len2 && unicode.IsDigit(runes2[idx2]) {
				idx2++
			}

			num1, _ := strconv.ParseUint(string(runes1[start1:idx1]), 10, 64)
			num2, _ := strconv.ParseUint(string(runes2[start2:idx2]), 10, 64)

			if num1 != num2 {
				return num1 < num2
			}
			if (idx1 - start1) != (idx2 - start2) {
				return (idx1 - start1) < (idx2 - start2)
			}
			continue
		}

		if r1 != r2 {
			return unicode.ToLower(r1) < unicode.ToLower(r2)
		}
		idx1++
		idx2++
	}
	return len1 < len2
}

// SortFiles sorts a slice of file paths in natural human order.
func SortFiles(paths []string) {
	sort.Slice(paths, func(i, j int) bool {
		return NaturalLess(filepath.Base(paths[i]), filepath.Base(paths[j]))
	})
}
