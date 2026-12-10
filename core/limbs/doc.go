// SPDX-License-Identifier: Apache-2.0

// Package limbs provides reusable, allocation-free arbitrary-precision decimal
// limb arithmetic kernels operating on caller-supplied buffers.
//
// Limbs are stored little-endian in native base 10^18 (uint64 values in
// [0, 10^18)), with cross-architecture Comba, Karatsuba, and Toom-3
// multiplication, symmetric squaring, Mulders' short-product (MulTop),
// Möller–Granlund 2-by-1 reciprocal Knuth Algorithm D and recursive
// Burnikel–Ziegler division, Zimmermann Karatsuba SqrtRem, decimal shifts,
// divide-and-conquer binary radix conversions, and linear-time base-10^4
// (PostgreSQL NUMERIC) interop.
//
// Package limbs depends only on the Go standard library and core/arith,
// contains no mutable package state, and has no init functions.
package limbs
