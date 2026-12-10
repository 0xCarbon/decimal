// SPDX-License-Identifier: Apache-2.0

// Package fixed provides pointer-free (noscan) fixed-width decimal value types
// for GC-sensitive columnar storage, order books, SQL drivers, and SIMD batch
// operations:
//
//   - Dec64 (16 bytes, noscan): up to 19 full decimal digits (uint64 magnitude
//     up to 2^64-1) and a signed int32 base-ten exponent.
//   - Dec128 (24 bytes, noscan): up to 38 full decimal digits (arith.Uint128
//     magnitude up to 2^128-1) and a signed int32 base-ten exponent.
//   - NullDec64 (24 bytes, noscan) and NullDec128 (32 bytes, noscan):
//     pointer-free nullable wrappers for SQL, JSON, and text interop.
//
// All value types contain zero pointers so slices such as []Dec64 and []Dec128
// require no Go GC pointer scanning. Core arithmetic, comparison, parsing,
// formatting (AppendText), and batch summation (SumDec64, SumDec128) execute
// with zero heap allocations.
//
// Package fixed depends only on the Go standard library, core/arith, and
// internal packages; it never imports the root decimal package, contains no
// mutable package state, and has no init functions.
package fixed
