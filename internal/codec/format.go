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
