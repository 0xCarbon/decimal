// SPDX-License-Identifier: Apache-2.0

package tariff

import (
	"math"
	"math/bits"
	"runtime"
	"testing"
)

func TestTallyAndCheckedOps(t *testing.T) {
	t.Parallel()
	var tl Tally
	if got := tl.Add(10, 20, 30); got != 60 || tl.Overflow {
		t.Fatalf("Add(10,20,30) = (%d, %v), want (60, false)", got, tl.Overflow)
	}
	if got := tl.Mul(7, 9); got != 63 || tl.Overflow {
		t.Fatalf("Mul(7,9) = (%d, %v), want (63, false)", got, tl.Overflow)
	}
	tl.Add(math.MaxUint64, 1)
	if !tl.Overflow {
		t.Fatal("expected Overflow on MaxUint64 + 1")
	}

	var tl2 Tally
	tl2.Mul(1<<40, 1<<30)
	if !tl2.Overflow {
		t.Fatal("expected Overflow on (1<<40)*(1<<30)")
	}

	if v, ok := CheckedAdd(100, 23); !ok || v != 123 {
		t.Fatalf("CheckedAdd(100,23) = (%d,%v)", v, ok)
	}
	if _, ok := CheckedAdd(math.MaxUint64, 1); ok {
		t.Fatal("CheckedAdd(MaxUint64, 1) succeeded")
	}
	if v, ok := CheckedMul(12, 13); !ok || v != 156 {
		t.Fatalf("CheckedMul(12,13) = (%d,%v)", v, ok)
	}
	if _, ok := CheckedMul(math.MaxUint64, 2); ok {
		t.Fatal("CheckedMul(MaxUint64, 2) succeeded")
	}
}

func TestAllocBoundAndRoundPage(t *testing.T) {
	t.Parallel()
	var tl Tally
	if got := AllocBound(&tl, 0); got != 0 || tl.Overflow {
		t.Fatalf("AllocBound(0) = (%d, %v)", got, tl.Overflow)
	}
	for _, n := range []uint64{1, 8, 16, 24, 32, 64, 128, 1024, 4096, SmallAllocMax} {
		got := AllocBound(&tl, n)
		if got < n || got%SmallAlignBytes != 0 || tl.Overflow {
			t.Fatalf("AllocBound(%d) = %d (overflow=%v)", n, got, tl.Overflow)
		}
	}
	for _, n := range []uint64{SmallAllocMax + 1, 40000, 65536, 1 << 20} {
		got := AllocBound(&tl, n)
		if got < n || got%PageSize != 0 || tl.Overflow {
			t.Fatalf("large AllocBound(%d) = %d (overflow=%v)", n, got, tl.Overflow)
		}
	}
	var ov Tally
	AllocBound(&ov, math.MaxUint64)
	if !ov.Overflow {
		t.Fatal("expected overflow for AllocBound(MaxUint64)")
	}

	if p, ok := RoundPage(0); !ok || p != 0 {
		t.Fatalf("RoundPage(0) = (%d,%v)", p, ok)
	}
	if p, ok := RoundPage(1); !ok || p != PageSize {
		t.Fatalf("RoundPage(1) = (%d,%v)", p, ok)
	}
	if p, ok := RoundPage(PageSize); !ok || p != PageSize {
		t.Fatalf("RoundPage(PageSize) = (%d,%v)", p, ok)
	}
	if _, ok := RoundPage(math.MaxUint64); ok {
		t.Fatal("RoundPage(MaxUint64) succeeded")
	}
}

func TestTargetsAndLimits(t *testing.T) {
	t.Parallel()
	rt := RuntimeTarget()
	if rt.WordBits != uint64(bits.UintSize) {
		t.Fatalf("RuntimeTarget().WordBits = %d, want %d", rt.WordBits, bits.UintSize)
	}
	if rt.MaxObjectBytes == 0 || rt.MaxAddressBytes == 0 || rt.MaxInt == 0 {
		t.Fatalf("RuntimeTarget() has zero ceiling: %+v", rt)
	}
	if DisplayLimit() == 0 || DisplayLimit() > uint64(math.MaxInt) {
		t.Fatalf("DisplayLimit() = %d out of range", DisplayLimit())
	}

	for _, tc := range []struct {
		goos, goarch string
		wordBits     uint64
		wantOK       bool
	}{
		{"linux", "amd64", 64, true},
		{"linux", "arm64", 64, true},
		{"ios", "arm64", 64, true},
		{"js", "wasm", 64, true},
		{"linux", "386", 32, true},
		{"linux", "mips", 32, true},
		{"linux", "amd64", 16, false},
	} {
		obj, addr, ok := RuntimeLimits(tc.goos, tc.goarch, tc.wordBits)
		if ok != tc.wantOK {
			t.Fatalf("RuntimeLimits(%s,%s,%d) ok=%v want %v", tc.goos, tc.goarch, tc.wordBits, ok, tc.wantOK)
		}
		if ok && (obj == 0 || addr == 0) {
			t.Fatalf("RuntimeLimits(%s,%s,%d) returned zero limit", tc.goos, tc.goarch, tc.wordBits)
		}
	}

	if _, _, ok := PortableLimits(32); !ok {
		t.Fatal("PortableLimits(32) failed")
	}
	if _, _, ok := PortableLimits(64); !ok {
		t.Fatal("PortableLimits(64) failed")
	}
	if _, _, ok := PortableLimits(128); ok {
		t.Fatal("PortableLimits(128) unexpectedly succeeded")
	}

	if zero := TargetFor(runtime.GOOS, runtime.GOARCH, 0); zero != (Target{}) {
		t.Fatalf("TargetFor(0) = %+v, want zero Target", zero)
	}
}

func TestSafeBitLengthAndAdmitted(t *testing.T) {
	t.Parallel()
	if n, ok := SafeBitLength(1, 1, 64); !ok || n != 1 {
		t.Fatalf("SafeBitLength(1,1,64) = (%d,%v)", n, ok)
	}
	if n, ok := SafeBitLength(2, 0x8000_0000_0000_0000, 64); !ok || n != 128 {
		t.Fatalf("SafeBitLength(2,MSB,64) = (%d,%v)", n, ok)
	}
	if n, ok := SafeBitLength(3, 1<<31, 32); !ok || n != 96 {
		t.Fatalf("SafeBitLength(3,MSB32,32) = (%d,%v)", n, ok)
	}
	if _, ok := SafeBitLength(0, 1, 64); ok {
		t.Fatal("SafeBitLength(0,1,64) succeeded")
	}
	if _, ok := SafeBitLength(1, 0, 64); ok {
		t.Fatal("SafeBitLength(1,0,64) succeeded")
	}
	if _, ok := SafeBitLength(1, 1<<32, 32); ok {
		t.Fatal("SafeBitLength with top>32 bits on 32-bit target succeeded")
	}
	if _, ok := SafeBitLength(math.MaxUint64, 1, 64); ok {
		t.Fatal("SafeBitLength overflow succeeded")
	}

	if !Admitted(0, math.MaxUint64) || !Admitted(10, 10) || Admitted(10, 11) {
		t.Fatal("Admitted semantics broken")
	}
}
