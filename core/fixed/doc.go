// SPDX-License-Identifier: Apache-2.0

// Package fixed provides pointer-free (noscan) fixed-width decimal value types
// for GC-sensitive columnar storage, order books, SQL drivers, and SIMD batch
// operations:
//
//   - Dec64 (16 bytes, noscan): up to 19 significant digits (uint64 coefficient)
//     and a full int32 exponent.
//   - Dec128 (24 bytes, noscan): up to 38 significant digits (arith.Uint128
//     coefficient) and a full int32 exponent.
//   - NullDec64 and NullDec128: pointer-free nullable wrappers.
//
// Wave 1 establishes the package layout and core value types; Waves 3–4 add
// full fixed-width arithmetic, SQL/JSON codecs, and multi-ISA SIMD batch
// Sum/Add/Sub/Cmp kernels.
//
// Package fixed depends only on the Go standard library and core/arith,
// contains no mutable package state, and has no init functions.
package fixed
