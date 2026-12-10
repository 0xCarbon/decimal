// SPDX-License-Identifier: Apache-2.0

//go:build !purego

package unsafeutil

import "unsafe"

// PureGo reports whether the build uses the zero-unsafe purego implementation.
const PureGo = false

// Slice constructs a slice of length n starting at ptr without allocating.
// It returns nil when ptr is nil or n <= 0.
func Slice[T any](ptr *T, n int) []T {
	if ptr == nil || n <= 0 {
		return nil
	}
	return unsafe.Slice(ptr, n)
}

// StringBytes returns a read-only zero-copy byte slice view of s.
// Callers must never mutate the returned slice.
func StringBytes(s string) []byte {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// Sizeof returns the size in bytes of a value of type T.
func Sizeof[T any]() uintptr {
	var zero T
	return unsafe.Sizeof(zero)
}
