// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"io"
	"strings"
)

// FormatSpacesChunk bounds each padding write to 4096 bytes.
const FormatSpacesChunk = 4096

// formatSpaces is built once so padding neither allocates nor refills a buffer
// per call. It is an unexported immutable string value.
var formatSpaces = strings.Repeat(" ", FormatSpacesChunk)

// FormatSpaces returns a string of n ASCII spaces, clamped to [0, FormatSpacesChunk].
func FormatSpaces(n int) string {
	if n <= 0 {
		return ""
	}
	if n > len(formatSpaces) {
		n = len(formatSpaces)
	}
	return formatSpaces[:n]
}

// WritePadding writes n ASCII spaces to w in bounded chunks, returning false on
// the first write error.
func WritePadding(w io.Writer, n int) bool {
	for n > 0 {
		chunk := min(n, len(formatSpaces))
		if _, err := io.WriteString(w, formatSpaces[:chunk]); err != nil {
			return false
		}
		n -= chunk
	}
	return true
}

// DisplaySink collects rendered bytes in a 64-byte stack chunk, flushing each
// full chunk into out when appending, or into large when building a string
// longer than 64 bytes.
type DisplaySink struct {
	chunk [64]byte
	n     int
	large *strings.Builder
	out   []byte
	off   int
}

// NewBuilderSink returns a DisplaySink backed by b when b is non-nil (for
// planned outputs exceeding 64 bytes); when b is nil, output stays in the
// 64-byte stack chunk.
func NewBuilderSink(b *strings.Builder) DisplaySink {
	return DisplaySink{large: b}
}

// NewSliceSink returns a DisplaySink that flushes into the pre-sized slice out.
func NewSliceSink(out []byte) DisplaySink {
	return DisplaySink{out: out}
}

// ChunkLen returns the size of the inline stack staging buffer.
func (s *DisplaySink) ChunkLen() int { return len(s.chunk) }

// Put writes one byte to the sink, flushing only when the 64-byte chunk fills.
func (s *DisplaySink) Put(c byte) {
	if s.n == len(s.chunk) {
		s.Flush()
	}
	s.chunk[s.n] = c
	s.n++
}

// PutBytes writes all bytes in p to the sink.
func (s *DisplaySink) PutBytes(p []byte) {
	for _, c := range p {
		s.Put(c)
	}
}

// Flush stays out of line so that Put, inlined at every byte, carries only the
// chunk check.
//
//go:noinline
func (s *DisplaySink) Flush() {
	if s.out != nil {
		s.off += copy(s.out[s.off:], s.chunk[:s.n])
	} else if s.large != nil {
		s.large.Write(s.chunk[:s.n])
	}
	s.n = 0
}

// FinishString returns the accumulated string for a builder/stack sink.
func (s *DisplaySink) FinishString() string {
	if s.large == nil {
		return string(s.chunk[:s.n])
	}
	s.large.Write(s.chunk[:s.n])
	s.n = 0
	return s.large.String()
}

// FinishSlice copies any remaining staged bytes into the target slice and
// returns the total number of bytes written.
func (s *DisplaySink) FinishSlice() int {
	if s.out != nil && s.n > 0 {
		s.off += copy(s.out[s.off:], s.chunk[:s.n])
		s.n = 0
	}
	return s.off
}
