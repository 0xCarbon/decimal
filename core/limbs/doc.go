// SPDX-License-Identifier: Apache-2.0

// Package limbs provides reusable, allocation-free arbitrary-precision decimal
// limb arithmetic kernels operating on caller-supplied buffers.
//
// In Wave 1, limbs are stored little-endian in base 10^9 (uint32 values in
// [0, 10^9)), with paired base-10^18 Comba and Karatsuba multiplication,
// Knuth Algorithm D division, decimal shifts, and binary radix conversions.
// Waves 3–4 evolve the native representation to base 10^18 uint64 limbs with
// subquadratic Toom-3 multiplication, Burnikel–Ziegler division, and
// Zimmermann Karatsuba square root.
//
// Package limbs depends only on the Go standard library and core/arith,
// contains no mutable package state, and has no init functions.
package limbs
