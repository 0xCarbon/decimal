// SPDX-License-Identifier: Apache-2.0

// Package text provides reusable, zero-allocation decimal lexical scanning and
// digit parsing/formatting primitives over any string or []byte carrier.
//
// DigitSpan and ZeroSpan dispatch to multi-ISA internal/simd kernels when
// built with GOEXPERIMENT=simd and use portable 5-op SWAR loops with zero
// unsafe or SIMD dependencies otherwise.
//
// Package text depends only on the Go standard library, core/arith, and
// internal/simd, contains no mutable package state, and has no init functions.
package text
