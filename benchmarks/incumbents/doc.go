// SPDX-License-Identifier: Apache-2.0

// Package incumbents compares github.com/0xCarbon/decimal with other Go
// decimal libraries on the F1–F12 benchmark portfolio. It is a separate
// module so that the library and its own benchmarks stay free of
// third-party dependencies; nothing imports it.
//
// Shared corpora, fixtures, independent math/big oracles, and decimal
// benchmark runners are imported directly from
// github.com/0xCarbon/decimal/benchmarks/workloads.
package incumbents
