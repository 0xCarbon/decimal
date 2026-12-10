// SPDX-License-Identifier: Apache-2.0

//go:build purego

package unsafeutil

import "reflect"

// PureGo reports whether the build uses the zero-unsafe purego implementation.
const PureGo = true

// Slice is the zero-unsafe fallback for Slice. Without unsafe, arbitrary
// pointer arithmetic past a single element is impossible, so callers under
// -tags purego keep slice-backed holders; Slice returns nil for nil/non-positive
// lengths or multi-element requests and a single-element slice copy for n == 1.
func Slice[T any](ptr *T, n int) []T {
	if ptr == nil || n != 1 {
		return nil
	}
	return []T{*ptr}
}

// StringBytes returns a byte copy of s without using package unsafe.
// Callers must treat the returned slice as read-only for parity with !purego.
func StringBytes(s string) []byte {
	if len(s) == 0 {
		return nil
	}
	return []byte(s)
}

// Sizeof returns the size in bytes of a value of type T without using unsafe.
func Sizeof[T any]() uintptr {
	return reflect.TypeFor[T]().Size()
}

// Uint64View returns nil under -tags purego so callers use their scalar path.
func Uint64View[T any](s []T) []uint64 {
	return nil
}
