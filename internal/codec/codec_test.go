// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
)

type failWriter struct{ failAfter int }

func (w *failWriter) Write(p []byte) (int, error) {
	if len(p) > w.failAfter {
		n := w.failAfter
		w.failAfter = 0
		return n, errors.New("write failed")
	}
	w.failAfter -= len(p)
	return len(p), nil
}

func TestFormatSpacesAndWritePadding(t *testing.T) {
	t.Parallel()
	if got := FormatSpaces(-5); got != "" {
		t.Fatalf("FormatSpaces(-5) = %q, want empty", got)
	}
	if got := FormatSpaces(0); got != "" {
		t.Fatalf("FormatSpaces(0) = %q, want empty", got)
	}
	if got := FormatSpaces(10); got != strings.Repeat(" ", 10) {
		t.Fatalf("FormatSpaces(10) = %q", got)
	}
	if got := FormatSpaces(FormatSpacesChunk + 100); len(got) != FormatSpacesChunk {
		t.Fatalf("FormatSpaces(over) len = %d, want %d", len(got), FormatSpacesChunk)
	}

	var buf bytes.Buffer
	if !WritePadding(&buf, FormatSpacesChunk*2+17) {
		t.Fatal("WritePadding failed on bytes.Buffer")
	}
	if buf.Len() != FormatSpacesChunk*2+17 || buf.String() != strings.Repeat(" ", FormatSpacesChunk*2+17) {
		t.Fatalf("WritePadding wrote %d bytes", buf.Len())
	}

	fw := &failWriter{failAfter: 10}
	if WritePadding(fw, 20) {
		t.Fatal("WritePadding succeeded despite writer error")
	}
}

func TestDisplaySink(t *testing.T) {
	t.Parallel()
	// Stack-only path (<= 64 bytes).
	s := NewBuilderSink(nil)
	s.PutBytes([]byte("12345.67"))
	if got := s.FinishString(); got != "12345.67" {
		t.Fatalf("stack sink = %q, want 12345.67", got)
	}

	// Builder path (> 64 bytes).
	var b strings.Builder
	want := strings.Repeat("0123456789", 15)
	b.Grow(len(want))
	sb := NewBuilderSink(&b)
	sb.PutBytes([]byte(want))
	if got := sb.FinishString(); got != want {
		t.Fatalf("builder sink len=%d want len=%d", len(got), len(want))
	}

	// Slice path.
	out := make([]byte, len(want))
	ss := NewSliceSink(out)
	ss.PutBytes([]byte(want))
	if n := ss.FinishSlice(); n != len(want) || string(out) != want {
		t.Fatalf("slice sink n=%d got=%q", n, out)
	}
}

func TestJSONWhitespaceAndEnvelope(t *testing.T) {
	t.Parallel()
	for _, b := range []byte{' ', '\t', '\n', '\r'} {
		if !IsJSONSpace(b) {
			t.Fatalf("IsJSONSpace(%q) = false", b)
		}
	}
	for _, b := range []byte{'\v', '\f', '0', '"', 'a'} {
		if IsJSONSpace(b) {
			t.Fatalf("IsJSONSpace(%q) = true", b)
		}
	}
	if got := TrimJSONSpace([]byte(" \t\r\n123.45\n\t ")); string(got) != "123.45" {
		t.Fatalf("TrimJSONSpace = %q, want 123.45", got)
	}
	if got := TrimJSONSpace([]byte("123.45")); string(got) != "123.45" {
		t.Fatalf("TrimJSONSpace fast path = %q", got)
	}
	if got := TrimJSONSpace([]byte("   ")); len(got) != 0 {
		t.Fatalf("TrimJSONSpace all spaces = %q", got)
	}

	if total, ok := JSONDecodeEnvelope(10, 8, 100); !ok || total != 26 {
		t.Fatalf("JSONDecodeEnvelope(10,8,100) = (%d,%v), want (26,true)", total, ok)
	}
	if _, ok := JSONDecodeEnvelope(1, 0, 100); ok {
		t.Fatal("JSONDecodeEnvelope accepted rawBytes < 2")
	}
	if _, ok := JSONDecodeEnvelope(10, 9, 100); ok {
		t.Fatal("JSONDecodeEnvelope accepted decodedBytes > rawBytes-2")
	}
	if _, ok := JSONDecodeEnvelope(math.MaxUint64, math.MaxUint64-2, math.MaxUint64); ok {
		t.Fatal("JSONDecodeEnvelope accepted overflow")
	}
}

func TestJSONHex4AndWalkJSONQuoted(t *testing.T) {
	t.Parallel()
	if r, ok := JSONHex4([]byte("0039")); !ok || r != '9' {
		t.Fatalf("JSONHex4(0039) = (%U,%v)", r, ok)
	}
	if r, ok := JSONHex4([]byte("aBcF")); !ok || r != 0xABCF {
		t.Fatalf("JSONHex4(aBcF) = (%U,%v)", r, ok)
	}
	if _, ok := JSONHex4([]byte("003")); ok {
		t.Fatal("JSONHex4 accepted 3 bytes")
	}
	if _, ok := JSONHex4([]byte("003g")); ok {
		t.Fatal("JSONHex4 accepted invalid hex")
	}

	valid := []struct {
		token string
		want  string
	}{
		{`""`, ""},
		{`"123.45"`, "123.45"},
		{`"\"\\\/\b\f\n\r\t"`, "\"\\/\b\f\n\r\t"},
		{`"\u0031\u0032\u002e\u0035"`, "12.5"},
		{`"\uD83D\uDE00"`, "😀"},
		{`"\uD800"`, "\uFFFD"},
		{`"\uDC00"`, "\uFFFD"},
		{`"café"`, "café"},
	}
	for _, tc := range valid {
		n, ok := WalkJSONQuoted([]byte(tc.token), nil)
		if !ok || n != len(tc.want) {
			t.Fatalf("WalkJSONQuoted(%s, nil) = (%d,%v), want (%d,true)", tc.token, n, ok, len(tc.want))
		}
		buf := make([]byte, n)
		gotN, ok := WalkJSONQuoted([]byte(tc.token), buf)
		if !ok || gotN != n || string(buf) != tc.want {
			t.Fatalf("WalkJSONQuoted(%s, buf) = (%d,%v,%q), want %q", tc.token, gotN, ok, buf, tc.want)
		}
		if n > 0 {
			if _, ok := WalkJSONQuoted([]byte(tc.token), make([]byte, n-1)); ok {
				t.Fatalf("WalkJSONQuoted(%s) accepted short dst", tc.token)
			}
		}
	}

	invalid := [][]byte{
		[]byte(``),
		[]byte(`"`),
		[]byte(`123`),
		[]byte(`"unterminated`),
		[]byte(`"a"b"`),
		[]byte(`"bad\xescape"`),
		[]byte(`"bad\u123"`),
		[]byte(`"bad\u123g"`),
		[]byte("\"ctrl\x01char\""),
		[]byte("\"ctrl\nchar\""),
		{'"', 0xFF, '"'},
		[]byte(`"trailing\`),
	}
	for _, tok := range invalid {
		if _, ok := WalkJSONQuoted(tok, nil); ok {
			t.Fatalf("WalkJSONQuoted(%q) unexpectedly succeeded", tok)
		}
	}
}
