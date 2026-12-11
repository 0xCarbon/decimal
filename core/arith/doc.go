// SPDX-License-Identifier: Apache-2.0

// Package arith provides low-level, zero-allocation decimal arithmetic
// primitives for power users and higher-level packages in this module:
//
//   - RoundingMode, HalfClass, and ContextSpec for exact rounding decisions
//     and context configuration without importing the root decimal package.
//   - Uint128 and Uint256 unsigned fixed-width integers with register-friendly
//     layouts and powers-of-ten tables.
//   - Branch-minimal Möller–Granlund reciprocal division by powers of ten
//     (DivPow10Word, DivPow10Uint128, DivMod2By1) without hardware DIVQ.
//   - Decimal digit-count and trailing-zero primitives (Digits10Word,
//     TrailingZeros10Word, StripTrailingZeros10Word).
//
// Package arith depends exclusively on the Go standard library, contains no
// mutable package state, and has no init functions. Hot leaf helpers are sized
// to stay within Go's cross-package inlining budget.
package arith
