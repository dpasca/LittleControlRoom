package linescan

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestScannerSkipsOversizedLinesAndContinues(t *testing.T) {
	long := strings.Repeat("x", 3*readBufferBytes)
	for _, test := range []struct {
		name    string
		input   string
		max     int
		want    []string
		skipped int
	}{
		{name: "empty", input: "", max: 8},
		{name: "line endings", input: "a\r\n\nb", max: 8, want: []string{"a", "", "b"}},
		{name: "exact limit", input: "12345678\n", max: 8, want: []string{"12345678"}},
		{name: "oversized middle", input: "a\n123456789\nb\n", max: 8, want: []string{"a", "b"}, skipped: 1},
		{name: "oversized tail", input: "a\n123456789", max: 8, want: []string{"a"}, skipped: 1},
		{name: "spans read buffer", input: long + "\nb\n", max: len(long), want: []string{long, "b"}},
		{name: "oversized spans read buffer", input: long + "\nb\n", max: readBufferBytes, want: []string{"b"}, skipped: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			sc := NewSize(strings.NewReader(test.input), test.max)
			var got []string
			for sc.Scan() {
				got = append(got, sc.Text())
			}
			if err := sc.Err(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, test.want) || sc.Skipped() != test.skipped {
				t.Fatalf("got %d lines, %d skipped; want %d lines, %d skipped", len(got), sc.Skipped(), len(test.want), test.skipped)
			}
		})
	}
}

func TestScannerReportsReadErrorAfterPartialLine(t *testing.T) {
	failure := errors.New("read failed")
	sc := New(io.MultiReader(strings.NewReader("a\npart"), iotest.ErrReader(failure)))
	var got []string
	for sc.Scan() {
		got = append(got, sc.Text())
	}
	if !slices.Equal(got, []string{"a", "part"}) || !errors.Is(sc.Err(), failure) {
		t.Fatalf("lines = %q, err = %v", got, sc.Err())
	}
}
