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

// Uint64View reinterprets a contiguous slice s of fixed-size elements whose
// element size is a positive multiple of 8 bytes as a []uint64 without
// allocating. Callers must not mutate pointer fields through the returned view.
func Uint64View[T any](s []T) []uint64 {
	if len(s) == 0 {
		return nil
	}
	var zero T
	sz := unsafe.Sizeof(zero)
	if sz == 0 || sz%8 != 0 {
		return nil
	}
	return unsafe.Slice((*uint64)(unsafe.Pointer(&s[0])), len(s)*int(sz/8))
}
