// SPDX-License-Identifier: Apache-2.0

// Package cost provides pre-execution resource budgets, shape descriptors,
// adaptive evaluation bounds, and the 32 Estimate* cost estimators for
// arbitrary-precision decimal operations.
//
// All estimators operate purely on operand shapes (Shape, SumShape) and
// arith.ContextSpec / arith.RoundingMode without importing the root decimal
// package. Refusals are returned as bare ErrorCode values with zero heap
// allocations.
//
// Package cost depends only on the Go standard library and core/arith,
// contains no mutable package state, and has no init functions.
package cost
