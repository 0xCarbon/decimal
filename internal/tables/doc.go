// SPDX-License-Identifier: Apache-2.0

// Package tables holds precomputed read-only lookup tables (128-bit binary64
// powers of five and exact dyadic expansions, plus future Wave 5 Tang/Gal
// elementary and mathematical constant tables).
//
// Backing arrays are unexported and accessed through inlineable value-returning
// functions so no external caller can mutate table entries and checkstate stays
// strictly zero-exported-vars.
package tables
