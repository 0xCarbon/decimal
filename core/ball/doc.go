// SPDX-License-Identifier: Apache-2.0

// Package ball provides certified binary-radix (base-2^64) midpoint-radius
// ball arithmetic and reusable evaluation workspaces for correctly rounded
// elementary, trigonometric, hyperbolic, and constant computations.
//
// Wave 1 establishes the package layout and core Ball and Workspace shells;
// Wave 5 populates the full Tier-1 (p <= 34 stack-only Tang/Gal) and Tier-2
// (arbitrary-precision binary-splitting / AGM) certified transcendental engine.
//
// Package ball depends only on the Go standard library, core/arith, and
// core/limbs, contains no mutable package state, and has no init functions.
package ball
