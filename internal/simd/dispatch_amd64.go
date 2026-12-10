// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package simd

import "simd/archsimd"

// HasAVX512 reports whether the CPU supports AVX-512 (F+CD+BW+DQ+VL).
// It is an inlineable read-only predicate with zero mutable state.
func HasAVX512() bool { return archsimd.X86.AVX512() }

// HasAVX2 reports whether the CPU supports AVX2.
// It is an inlineable read-only predicate with zero mutable state.
func HasAVX2() bool { return archsimd.X86.AVX2() }

// HasAVX reports whether the CPU supports AVX (128-bit VEX).
// It is an inlineable read-only predicate with zero mutable state.
func HasAVX() bool { return archsimd.X86.AVX() }
