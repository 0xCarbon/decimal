// SPDX-License-Identifier: Apache-2.0

// Package simd encapsulates all direct simd/archsimd multi-ISA vector kernels
// and their bit-identical SWAR/scalar twins. No other package in the module may
// import simd/archsimd, and no archsimd vector type escapes this package.
//
// Runtime CPU dispatch on amd64 uses inlineable read-only archsimd.X86.*()
// feature predicates with zero init() functions and zero mutable package state.
package simd
