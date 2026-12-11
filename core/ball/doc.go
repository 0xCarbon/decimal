// SPDX-License-Identifier: Apache-2.0

// Package ball provides a certified binary-radix (base-2^64) midpoint-radius
// transcendental engine and reusable evaluation workspaces for correctly
// rounded elementary, trigonometric, hyperbolic, and constant computations.
//
// It implements two complementary tiers:
//   - Tier-1 (Ball128 for p <= 16 and Ball256 for p <= 34): 100% stack-allocated
//     fixed-width midpoint + binary exponent + certified ULP error radius, backed
//     by generous Tang/Gal lookup tables in internal/tables and fast inline
//     decimal<->binary bridges (FromDecimalInline128/256, RoundToDecimalInline).
//     Table Maker's Dilemma boundaries return decided=false for Tier-2 escalation.
//   - Tier-2 (Ball + Workspace): arbitrary-precision base-2^64 midpoint-radius
//     arithmetic with Karatsuba multiplication/squaring, Newton reciprocal and
//     inverse-sqrt, precomputed 4096-bit constants with binary-splitting
//     Chudnovsky pi and Brent AGM ln2/ln10 cached in Workspace, Paterson-Stockmeyer
//     rectangular series splitting, AGM logarithm, Payne-Hanek high-precision
//     trigonometric range reduction, and phase-boundary budget/fuel hooks.
//
// Package ball depends only on the Go standard library, core/arith, core/limbs,
// and internal/tables, contains no mutable package state, and has no init functions.
package ball
