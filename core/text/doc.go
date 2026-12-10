// SPDX-License-Identifier: Apache-2.0

// Package text provides reusable, zero-allocation decimal lexical scanning and
// SWAR digit parsing/formatting primitives over any string or []byte carrier.
//
// In Wave 1 Stage 1A, DigitSpan and ZeroSpan use portable 5-op SWAR loops
// with zero unsafe or SIMD dependencies; Stage 1B and Wave 6 wire multi-ISA
// internal/simd acceleration behind the same exported API.
//
// Package text depends only on the Go standard library and core/arith,
// contains no mutable package state, and has no init functions.
package text
