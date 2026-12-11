// SPDX-License-Identifier: Apache-2.0

package unsafeutil

import (
	"bytes"
	"math/big"
	"reflect"
	"testing"
)

func TestStringBytes(t *testing.T) {
	t.Parallel()
	cases := []string{
		"",
		"0",
		"12345678901234567890",
		"hello, 世界",
	}
	for _, s := range cases {
		got := StringBytes(s)
		if len(s) == 0 {
			if got != nil {
				t.Fatalf("StringBytes(%q) = %v, want nil", s, got)
			}
			continue
		}
		if !bytes.Equal(got, []byte(s)) {
			t.Fatalf("StringBytes(%q) = %q, want %q", s, got, s)
		}
	}
}

func TestStringBytesZeroAlloc(t *testing.T) {
	if PureGo {
		t.Skip("purego copies string bytes")
	}
	s := "12345678901234567890123456789012"
	allocs := testing.AllocsPerRun(1000, func() {
		b := StringBytes(s)
		if len(b) != len(s) {
			t.Fatalf("unexpected length %d", len(b))
		}
	})
	if allocs != 0 {
		t.Fatalf("StringBytes allocated %.1f times/op, want 0", allocs)
	}
}

func TestSizeof(t *testing.T) {
	t.Parallel()
	type sample struct {
		a uint64
		b int32
		c bool
	}
	if got, want := Sizeof[byte](), reflect.TypeFor[byte]().Size(); got != want {
		t.Fatalf("Sizeof[byte] = %d, want %d", got, want)
	}
	if got, want := Sizeof[uint64](), reflect.TypeFor[uint64]().Size(); got != want {
		t.Fatalf("Sizeof[uint64] = %d, want %d", got, want)
	}
	if got, want := Sizeof[sample](), reflect.TypeFor[sample]().Size(); got != want {
		t.Fatalf("Sizeof[sample] = %d, want %d", got, want)
	}
	if got, want := Sizeof[big.Int](), reflect.TypeFor[big.Int]().Size(); got != want {
		t.Fatalf("Sizeof[big.Int] = %d, want %d", got, want)
	}
	if got, want := Sizeof[big.Rat](), reflect.TypeFor[big.Rat]().Size(); got != want {
		t.Fatalf("Sizeof[big.Rat] = %d, want %d", got, want)
	}
}

func TestSlice(t *testing.T) {
	t.Parallel()
	if got := Slice[uint64](nil, 4); got != nil {
		t.Fatalf("Slice(nil, 4) = %v, want nil", got)
	}
	arr := [4]uint64{10, 20, 30, 40}
	if got := Slice(&arr[0], 0); got != nil {
		t.Fatalf("Slice(&arr[0], 0) = %v, want nil", got)
	}
	if got := Slice(&arr[0], -1); got != nil {
		t.Fatalf("Slice(&arr[0], -1) = %v, want nil", got)
	}
	one := Slice(&arr[0], 1)
	if len(one) != 1 || one[0] != 10 {
		t.Fatalf("Slice(&arr[0], 1) = %v, want [10]", one)
	}
	if PureGo {
		if got := Slice(&arr[0], 4); got != nil {
			t.Fatalf("purego Slice(&arr[0], 4) = %v, want nil", got)
		}
		return
	}
	full := Slice(&arr[0], 4)
	if len(full) != 4 || full[0] != 10 || full[1] != 20 || full[2] != 30 || full[3] != 40 {
		t.Fatalf("Slice(&arr[0], 4) = %v, want [10 20 30 40]", full)
	}
	if &full[2] != &arr[2] {
		t.Fatalf("Slice did not alias backing array")
	}
}
