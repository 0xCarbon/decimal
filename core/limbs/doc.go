// SPDX-License-Identifier: Apache-2.0

// Package limbs provides reusable, allocation-free arbitrary-precision decimal
// limb arithmetic kernels operating on caller-supplied buffers.
//
// Limbs are stored little-endian in native base 10^18 (uint64 values in
// [0, 10^18)), with Comba and Karatsuba multiplication, Möller–Granlund
// reciprocal Knuth Algorithm D division, decimal shifts, binary radix
// conversions, and linear-time base-10^4 (PostgreSQL NUMERIC) interop.
//
// Package limbs depends only on the Go standard library and core/arith,
// contains no mutable package state, and has no init functions.
package limbs
