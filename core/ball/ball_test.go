// SPDX-License-Identifier: Apache-2.0

package ball_test

import (
	"testing"

	"github.com/0xCarbon/decimal/core/ball"
)

func TestBallBasics(t *testing.T) {
	t.Parallel()
	var z ball.Ball
	if !z.IsZero() || !z.IsExact() || z.PrecisionBits() != 0 {
		t.Fatalf("zero Ball mismatch: %+v", z)
	}
	b := ball.Ball{Mid: []uint64{0, 1 << 5}, Exp: -10, RadMant: 1, RadExp: -128}
	if b.IsZero() || b.IsExact() || b.PrecisionBits() != 70 {
		t.Fatalf("Ball mismatch: zero=%v exact=%v bits=%d", b.IsZero(), b.IsExact(), b.PrecisionBits())
	}
}

func TestWorkspaceReserveAndReset(t *testing.T) {
	t.Parallel()
	ws := ball.NewWorkspace(16)
	a := ws.Reserve(8)
	a[0] = 42
	b := ws.Reserve(8)
	b[7] = 99
	ws.Reset()
	c := ws.Reserve(8)
	if c[0] != 0 {
		t.Fatalf("Reserve after Reset did not clear slice: got %d", c[0])
	}
	big := ws.Reserve(64)
	if len(big) != 64 {
		t.Fatalf("Reserve(64) len = %d", len(big))
	}
}
