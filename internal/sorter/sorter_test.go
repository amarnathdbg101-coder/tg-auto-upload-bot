package sorter

import (
	"testing"
)

func TestNaturalLessAndSortFiles(t *testing.T) {
	files := []string{
		"/path/Lesson 10.mp4",
		"/path/Lesson 1.mp4",
		"/path/Lesson 2.mp4",
		"/path/Lesson 20.mp4",
	}

	SortFiles(files)

	expected := []string{
		"/path/Lesson 1.mp4",
		"/path/Lesson 2.mp4",
		"/path/Lesson 10.mp4",
		"/path/Lesson 20.mp4",
	}

	for i, f := range files {
		if f != expected[i] {
			t.Fatalf("at index %d got %q, want %q", i, f, expected[i])
		}
	}
}
