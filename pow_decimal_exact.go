// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/internal/tariff"
)

// Metered exact-integer base-10^9 helpers used by PowDecimal's exact
// rational-power and perfect-root solver (intRoot, intPower, intProduct,
// factorBase, exponentNumerator, powExact). Transcendental evaluation lives in
// core/ball (elementary.go).

const (
	evalExponentLimit        = 1 << 58
	evalExact                = math.MaxInt32
	evalLimbBase      uint64 = 1_000_000_000
)

var evalPowers = [10]uint32{
	1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000, 100_000_000, 1_000_000_000,
}

type evalNum struct {
	m   []uint32
	e   int64
	neg bool
}

func (x evalNum) isZero() bool { return len(x.m) == 0 }
func (x evalNum) top() int64   { return x.e + int64(len(x.m)) }

func evalOne(dst []uint32) evalNum {
	dst[0] = 1
	return evalNum{m: dst[:1]}
}

func evalSmall(buf []uint32, k uint64, neg bool) evalNum {
	n := 0
	for ; k != 0; n++ {
		buf[n] = uint32(k % evalLimbBase)
		k /= evalLimbBase
	}
	return evalNum{m: buf[:n], neg: neg && n > 0}
}

type evaluator struct {
	meter   evaluationMeter
	status  evaluationStatus
	objects uint64
}

func newEvaluator(budget Budget) evaluator {
	return evaluator{meter: newEvaluationMeter(budget)}
}

func (ev *evaluator) ok() bool { return ev.status.code == 0 }

func (ev *evaluator) fail(s evaluationStatus) {
	if ev.status.code == 0 {
		ev.status = s
	}
}

func (ev *evaluator) broken() { ev.fail(evaluationStatus{code: ErrInsufficientStorage}) }

func (ev *evaluator) charge(a uint64) bool {
	if ev.status.code != 0 {
		return false
	}
	if s := ev.meter.phase(a, 0); s.code != 0 {
		ev.status = s
		return false
	}
	return true
}

func (ev *evaluator) chargeProduct(x, y, z uint64) bool {
	p, ok1 := arithmeticMul(x, y)
	a, ok2 := arithmeticAdd(p, z)
	if !ok1 || !ok2 {
		if ev.meter.budget.MaxWork != 0 {
			ev.fail(ev.meter.unitRefusal())
		} else {
			ev.broken()
		}
		return false
	}
	return ev.charge(a)
}

type evalArena struct {
	free   []uint32
	ticket evaluationAllocation
	owned  bool
}

func (ev *evaluator) arena(limbs uint64) evalArena {
	if !ev.ok() {
		return evalArena{}
	}
	bytes, ok := arithmeticMul(limbs, 4)
	if !ok {
		if ev.meter.budget.MaxWork != 0 {
			ev.fail(ev.meter.unitRefusal())
		} else {
			ev.fail(evaluationStatus{code: ErrInsufficientStorage})
		}
		return evalArena{}
	}
	ticket, s := ev.meter.admitObject(bytes)
	if s.code != 0 {
		ev.fail(s)
		return evalArena{}
	}
	ev.objects++
	return evalArena{free: make([]uint32, limbs), ticket: ticket, owned: true}
}

func (ev *evaluator) release(a *evalArena) {
	if a.owned {
		ev.meter.release(a.ticket)
		*a = evalArena{}
	}
}

func (ev *evaluator) take(a *evalArena, n int) []uint32 {
	if !ev.ok() || n > len(a.free) {
		ev.broken()
		return nil
	}
	b := a.free[:n:n]
	a.free = a.free[n:]
	return b
}

func (ev *evaluator) checked(x evalNum) evalNum {
	if x.e > evalExponentLimit || x.e < -evalExponentLimit {
		ev.broken()
		return evalNum{}
	}
	return x
}

func (ev *evaluator) settle(dst []uint32, n int, e int64, neg, sticky bool, L int, up bool) evalNum {
	if !ev.charge(4*uint64(n) + 1) {
		return evalNum{}
	}
	m := evalTrimLimbs(dst[:n])
	away := up != neg
	if len(m) == 0 {
		if sticky && away {
			dst[0] = 1
			return ev.checked(evalNum{m: dst[:1], e: e, neg: neg})
		}
		return evalNum{}
	}
	if len(m) > L {
		drop := len(m) - L
		for _, limb := range m[:drop] {
			sticky = sticky || limb != 0
		}
		copy(dst, m[drop:])
		m = dst[:L]
		e += int64(drop)
	}
	if sticky && away {
		carry := true
		for i := range m {
			if m[i]++; uint64(m[i]) < evalLimbBase {
				carry = false
				break
			}
			m[i] = 0
		}
		if carry {
			e += int64(len(m))
			dst[0] = 1
			m = dst[:1]
		}
	}
	return ev.checked(evalNum{m: m, e: e, neg: neg})
}

func (ev *evaluator) round(dst []uint32, x evalNum, L int, up bool) evalNum {
	if !ev.charge(uint64(len(x.m))) || x.isZero() {
		return evalNum{}
	}
	keep := min(len(x.m), L)
	if keep+1 > cap(dst) {
		ev.broken()
		return evalNum{}
	}
	drop := len(x.m) - keep
	sticky := false
	for _, limb := range x.m[:drop] {
		sticky = sticky || limb != 0
	}
	copy(dst[:keep+1], x.m[drop:])
	return ev.settle(dst[:keep+1], keep, x.e+int64(drop), x.neg, sticky, L, up)
}

func (ev *evaluator) add(dst []uint32, a, b evalNum, L int, up bool) evalNum {
	if evalAliases(dst, a) || evalAliases(dst, b) {
		ev.broken()
		return evalNum{}
	}
	if a.isZero() {
		return ev.round(dst, b, L, up)
	}
	if b.isZero() {
		return ev.round(dst, a, L, up)
	}
	top := max(a.top(), b.top())
	bottom := max(min(a.e, b.e), top-int64(cap(dst)-2))
	span := int(top - bottom)
	if span < 1 || span+2 > cap(dst) {
		ev.broken()
		return evalNum{}
	}
	if !ev.charge(uint64(len(a.m)+len(b.m)) + 4*uint64(span+1)) {
		return evalNum{}
	}
	out := dst[:span+1]
	clear(out)
	stickyA := evalPlace(out, a, bottom)
	neg := a.neg
	if a.neg == b.neg {
		evalAccumulate(out, b, bottom, false)
	} else if evalAccumulate(out, b, bottom, true) {
		evalNegate(out)
		neg = !neg
	}
	stickyB := evalSticky(b, bottom)
	var c int
	if up {
		c = evalUnit(stickyA && !a.neg) + evalUnit(stickyB && !b.neg)
	} else {
		c = -evalUnit(stickyA && a.neg) - evalUnit(stickyB && b.neg)
	}
	neg = evalAddUnits(out, neg, c)
	return ev.settle(dst, span+1, bottom, neg, false, L, up)
}

func evalUnit(b bool) int {
	if b {
		return 1
	}
	return 0
}

func evalPlace(out []uint32, x evalNum, bottom int64) bool {
	from := max(int64(0), bottom-x.e)
	for i := from; i < int64(len(x.m)); i++ {
		out[x.e+i-bottom] = x.m[i]
	}
	return evalSticky(x, bottom)
}

func evalSticky(x evalNum, bottom int64) bool {
	below := min(max(int64(0), bottom-x.e), int64(len(x.m)))
	for _, limb := range x.m[:below] {
		if limb != 0 {
			return true
		}
	}
	return false
}

func evalAccumulate(out []uint32, x evalNum, bottom int64, subtract bool) bool {
	from := max(int64(0), bottom-x.e)
	var carry uint64
	i := x.e + from - bottom
	for j := from; j < int64(len(x.m)); j, i = j+1, i+1 {
		if subtract {
			v := uint64(out[i]) + evalLimbBase - uint64(x.m[j]) - carry
			out[i], carry = uint32(v%evalLimbBase), 1-v/evalLimbBase
		} else {
			v := uint64(out[i]) + uint64(x.m[j]) + carry
			out[i], carry = uint32(v%evalLimbBase), v/evalLimbBase
		}
	}
	for ; carry != 0 && i < int64(len(out)); i++ {
		if subtract {
			v := uint64(out[i]) + evalLimbBase - carry
			out[i], carry = uint32(v%evalLimbBase), 1-v/evalLimbBase
		} else {
			v := uint64(out[i]) + carry
			out[i], carry = uint32(v%evalLimbBase), v/evalLimbBase
		}
	}
	return carry != 0
}

func evalNegate(out []uint32) {
	carry := uint64(1)
	for i := range out {
		v := evalLimbBase - 1 - uint64(out[i]) + carry
		out[i], carry = uint32(v%evalLimbBase), v/evalLimbBase
	}
}

func evalAddUnits(out []uint32, neg bool, c int) bool {
	if c == 0 {
		return neg
	}
	mag := evalTrimLimbs(out)
	units := uint64(c)
	if c < 0 {
		units = uint64(-c)
	}
	switch {
	case len(mag) == 0:
		out[0] = uint32(units)
		return c < 0
	case (c > 0) != neg:
		carry := units
		for i := 0; carry != 0; i++ {
			v := uint64(out[i]) + carry
			out[i], carry = uint32(v%evalLimbBase), v/evalLimbBase
		}
		return neg
	case len(mag) == 1 && uint64(mag[0]) < units:
		out[0] = uint32(units - uint64(mag[0]))
		return !neg
	default:
		borrow := units
		for i := 0; borrow != 0; i++ {
			v := uint64(out[i]) + evalLimbBase - borrow
			out[i], borrow = uint32(v%evalLimbBase), 1-v/evalLimbBase
		}
		return neg
	}
}

func (ev *evaluator) mul(dst []uint32, a, b evalNum, L int, up bool) evalNum {
	if a.isZero() || b.isZero() {
		return evalNum{}
	}
	n := len(a.m) + len(b.m)
	if n+1 > cap(dst) || evalAliases(dst, a) || evalAliases(dst, b) {
		ev.broken()
		return evalNum{}
	}
	if !ev.chargeProduct(uint64(len(a.m)), uint64(len(b.m)), uint64(2*n)) {
		return evalNum{}
	}
	out := dst[:n]
	clear(out)
	evalFillMultiply(out, a.m, b.m)
	return ev.settle(dst, n, a.e+b.e, a.neg != b.neg, false, L, up)
}

func evalAliases(dst []uint32, x evalNum) bool {
	if cap(dst) == 0 || cap(x.m) == 0 {
		return false
	}
	return &dst[:cap(dst)][cap(dst)-1] == &x.m[:cap(x.m)][cap(x.m)-1]
}

func (ev *evaluator) divSmall(dst []uint32, a evalNum, d uint64, L int, up bool) evalNum {
	if a.isZero() {
		return evalNum{}
	}
	ext := max(0, L+1-len(a.m))
	n := len(a.m) + ext
	if d == 0 || d >= 1<<32 || n+1 > cap(dst) {
		ev.broken()
		return evalNum{}
	}
	if !ev.charge(uint64(n)) {
		return evalNum{}
	}
	var r uint64
	for i := n - 1; i >= 0; i-- {
		cur := r * evalLimbBase
		if i >= ext {
			cur += uint64(a.m[i-ext])
		}
		dst[i], r = uint32(cur/d), cur%d
	}
	return ev.settle(dst, n, a.e-int64(ext), a.neg, r != 0, L, up)
}

func (ev *evaluator) div(dst, scratch []uint32, a, b evalNum, L int, up bool) evalNum {
	if b.isZero() {
		ev.broken()
		return evalNum{}
	}
	if a.isZero() {
		return evalNum{}
	}
	vn := len(b.m)
	un := vn + L + 1
	if L+3 > cap(dst) || un+1+vn > cap(scratch) {
		ev.broken()
		return evalNum{}
	}
	if !ev.chargeProduct(uint64(L+2), uint64(2*vn+2), uint64(4*un+2*vn+len(a.m))) {
		return evalNum{}
	}
	u, v := scratch[:un+1], scratch[un+1:un+1+vn]
	clear(u)
	shift := un - len(a.m)
	sticky := false
	if shift >= 0 {
		copy(u[shift:], a.m)
	} else {
		for _, limb := range a.m[:-shift] {
			sticky = sticky || limb != 0
		}
		copy(u, a.m[-shift:])
	}
	copy(v, b.m)
	q, remZero := evalDivideLimbs(u, un, v, dst[:un-vn+1])
	return ev.settle(dst, len(q), a.e-int64(shift)-b.e, a.neg != b.neg, sticky || !remZero, L, up)
}

func (ev *evaluator) load(dst []uint32, v *coefficientView, digits uint64, e10 int64, neg bool, L int, up bool) evalNum {
	if v.count == 0 {
		return evalNum{}
	}
	q := e10 / 9
	if e10%9 < 0 {
		q--
	}
	shift := uint64(e10 - 9*q)
	total := int((digits + shift + 8) / 9)
	keep := min(total, L)
	low := total - keep
	if keep+1 > cap(dst) {
		ev.broken()
		return evalNum{}
	}
	if !ev.charge(uint64(total)) {
		return evalNum{}
	}
	for i := range keep {
		dst[i] = evalAlignedLimb(v, shift, uint64(low+i))
	}
	sticky := false
	for j := 0; j < low && !sticky; j++ {
		sticky = evalAlignedLimb(v, shift, uint64(j)) != 0
	}
	return ev.settle(dst, keep, q+int64(low), neg, sticky, L, up)
}

func cmpMag(a, b evalNum) int {
	switch {
	case a.isZero() && b.isZero():
		return 0
	case a.isZero():
		return -1
	case b.isZero():
		return 1
	case a.top() != b.top():
		if a.top() < b.top() {
			return -1
		}
		return 1
	}
	for i := a.top() - 1; i >= min(a.e, b.e); i-- {
		var x, y uint32
		if i >= a.e {
			x = a.m[i-a.e]
		}
		if i >= b.e {
			y = b.m[i-b.e]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func (ev *evaluator) finishExact(r []uint32, t, ideal int64, neg bool, ctx *Context, op string) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		result := ev.publish(r, t, neg)
		if !ev.ok() {
			return ev.failure(op)
		}
		return result, 0, nil
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	return ev.finish(r, divExactClass, t, etiny, ideal, neg, ctx, op)
}

func (ev *evaluator) finish(r []uint32, class divHalf, tPrime, etiny, ideal int64, neg bool, ctx *Context, op string) (Decimal, Conditions, error) {
	if !ev.charge(2*uint64(len(r)) + 4) {
		return ev.failure(op)
	}
	r = evalTrimLimbs(r)
	n18 := (len(r) + 1) / 2
	var stack [divStackLimbs]uint64
	var buf []uint64
	if n18+1 <= len(stack) {
		buf = stack[:n18+1]
	} else {
		buf = make([]uint64, n18+1)
	}
	r18 := evalPack18(buf, r)
	buf[len(r18)] = 0
	out, verdict := roundContext(r18, class, tPrime, etiny, ideal, neg, ctx)
	switch verdict {
	case contextOverflows:
		return ev.overflow(neg, ctx, op)
	case contextRefusesExact:
		return contextExactRefusal(op)
	case contextBroken:
		ev.broken()
		return ev.failure(op)
	}
	result := ev.publish18(out.r, out.exponent, neg)
	if !ev.ok() {
		return ev.failure(op)
	}
	return contextOutcome(result, out.events, ctx.traps, op)
}

func (ev *evaluator) overflow(neg bool, ctx *Context, op string) (Decimal, Conditions, error) {
	return ballFinishOverflow(&ev.meter, neg, *ctx, op)
}

func (ev *evaluator) publish(r []uint32, exponent int64, neg bool) Decimal {
	r = evalTrimLimbs(r)
	if len(r) == 0 {
		return ev.publish18(nil, exponent, neg)
	}
	n18 := (len(r) + 1) / 2
	var stack [divStackLimbs]uint64
	if n18 <= len(stack) {
		return ev.publish18(evalPack18(stack[:n18], r), exponent, neg)
	}
	if !ev.ok() {
		return Decimal{}
	}
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		ev.fail(evaluationStatus{code: ErrExponentRange})
		return Decimal{}
	}
	n := evalLimbsDigits(r)
	if s := ev.meter.resultDigits(n); s.code != 0 {
		ev.fail(s)
		return Decimal{}
	}
	var tally tariff.Tally
	heap := publishBytes(&tally, n, uint64(n18))
	if tally.Overflow {
		ev.fail(evaluationStatus{code: ErrInsufficientStorage})
		return Decimal{}
	}
	if s := ev.meter.phase(n, heap); s.code != 0 {
		ev.fail(s)
		return Decimal{}
	}
	if heap != 0 {
		if s := ev.meter.physical(uint64(n18)*8 + slowHolderBytes); s.code != 0 {
			ev.fail(s)
			return Decimal{}
		}
	}
	out := make([]uint64, n18)
	evalPack18(out, r)
	return publishOwned(out, int32(exponent), neg)
}

func (ev *evaluator) publish18(r []uint64, exponent int64, neg bool) Decimal {
	if !ev.ok() {
		return Decimal{}
	}
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		ev.fail(evaluationStatus{code: ErrExponentRange})
		return Decimal{}
	}
	r = trimLimbs(r)
	n := max(limbsDigits(r), 1)
	if s := ev.meter.resultDigits(n); s.code != 0 {
		ev.fail(s)
		return Decimal{}
	}
	var tally tariff.Tally
	heap := publishBytes(&tally, n, uint64(len(r)))
	if tally.Overflow {
		ev.fail(evaluationStatus{code: ErrInsufficientStorage})
		return Decimal{}
	}
	if s := ev.meter.phase(n, heap); s.code != 0 {
		ev.fail(s)
		return Decimal{}
	}
	if heap != 0 {
		if s := ev.meter.physical(uint64(len(r))*8 + slowHolderBytes); s.code != 0 {
			ev.fail(s)
			return Decimal{}
		}
	}
	if len(r) == 0 {
		return zeroDecimal(int32(exponent))
	}
	if n <= 38 {
		return publishInlineArithmetic(r, int32(exponent), neg)
	}
	return publishScratch(r, int32(exponent), neg)
}

func (ev *evaluator) failure(op string) (Decimal, Conditions, error) {
	if ev.status.code == 0 {
		ev.broken()
	}
	return Decimal{}, 0, evaluationFailure(op, ev.status)
}

func evalUint(x evalNum) (uint64, bool) {
	if x.isZero() {
		return 0, true
	}
	if x.e < 0 || x.top() > 3 {
		return 0, false
	}
	var v uint64
	for i := x.top() - 1; i >= 0; i-- {
		var limb uint64
		if i >= x.e {
			limb = uint64(x.m[i-x.e])
		}
		hi, lo := bits.Mul64(v, evalLimbBase)
		lo, carry := bits.Add64(lo, limb, 0)
		if hi != 0 || carry != 0 {
			return 0, false
		}
		v = lo
	}
	return v, true
}

func evalTrimLimbs(r []uint32) []uint32 {
	n := len(r)
	for n > 0 && r[n-1] == 0 {
		n--
	}
	return r[:n]
}

func evalLimbsDigits(r []uint32) uint64 {
	if len(r) == 0 {
		return 0
	}
	return uint64(len(r)-1)*9 + uint64(limbDigits(uint64(r[len(r)-1])))
}

func evalPack18(dst []uint64, src []uint32) []uint64 {
	src = evalTrimLimbs(src)
	n := (len(src) + 1) / 2
	for i := range n {
		v := uint64(src[2*i])
		if 2*i+1 < len(src) {
			v += uint64(src[2*i+1]) * evalLimbBase
		}
		dst[i] = v
	}
	return dst[:n]
}

func evalUnpackView(dst []uint32, v *coefficientView) int {
	n := 0
	for i := range v.count {
		w := v.limb(i)
		dst[n] = uint32(w % evalLimbBase)
		dst[n+1] = uint32(w / evalLimbBase)
		n += 2
	}
	return len(evalTrimLimbs(dst[:n]))
}

func evalLimb9(v *coefficientView, idx uint64) uint32 {
	limbIdx := idx / 2
	if limbIdx >= uint64(v.count) {
		return 0
	}
	w := v.limb(int(limbIdx))
	if idx%2 == 0 {
		return uint32(w % evalLimbBase)
	}
	return uint32(w / evalLimbBase)
}

func evalAlignedLimb(v *coefficientView, shift, index uint64) uint32 {
	whole, part := shift/9, shift%9
	if index < whole {
		return 0
	}
	src := index - whole
	if part == 0 {
		return evalLimb9(v, src)
	}
	scale := uint64(evalPowers[part])
	split := uint64(evalPowers[9-part])
	lo := (uint64(evalLimb9(v, src)) % split) * scale
	var hi uint64
	if src > 0 {
		hi = uint64(evalLimb9(v, src-1)) / split
	}
	return uint32(lo + hi)
}

func evalFillMultiply(out, a, b []uint32) {
	for i, ai := range a {
		if ai == 0 {
			continue
		}
		fa := uint64(ai)
		var carry uint64
		for j, bj := range b {
			s := uint64(out[i+j]) + fa*uint64(bj) + carry
			out[i+j] = uint32(s % evalLimbBase)
			carry = s / evalLimbBase
		}
		for k := i + len(b); carry != 0; k++ {
			s := uint64(out[k]) + carry
			out[k] = uint32(s % evalLimbBase)
			carry = s / evalLimbBase
		}
	}
}

func evalDivideLimbs(u []uint32, un int, v, q []uint32) ([]uint32, bool) {
	n := len(v)
	if n == 1 {
		d := uint64(v[0])
		var r uint64
		for i := un - 1; i >= 0; i-- {
			cur := r*evalLimbBase + uint64(u[i])
			q[i] = uint32(cur / d)
			r = cur % d
		}
		return evalTrimLimbs(q[:un]), r == 0
	}
	if un < n {
		return q[:0], len(evalTrimLimbs(u[:un])) == 0
	}
	m := un - n
	scale := evalLimbBase / (uint64(v[n-1]) + 1)
	if scale > 1 {
		var carry uint64
		for i := range un {
			s := uint64(u[i])*scale + carry
			u[i] = uint32(s % evalLimbBase)
			carry = s / evalLimbBase
		}
		u[un] = uint32(carry)
		carry = 0
		for i := range n {
			s := uint64(v[i])*scale + carry
			v[i] = uint32(s % evalLimbBase)
			carry = s / evalLimbBase
		}
	} else {
		u[un] = 0
	}
	v1, v2 := uint64(v[n-1]), uint64(v[n-2])
	for j := m; j >= 0; j-- {
		top := uint64(u[j+n])*evalLimbBase + uint64(u[j+n-1])
		qhat, rhat := top/v1, top%v1
		if qhat >= evalLimbBase {
			qhat = evalLimbBase - 1
			rhat = top - qhat*v1
		}
		for rhat < evalLimbBase && qhat*v2 > rhat*evalLimbBase+uint64(u[j+n-2]) {
			qhat--
			rhat += v1
		}
		var borrow int64
		for i := range n {
			p := qhat * uint64(v[i])
			lo, hi := p%evalLimbBase, p/evalLimbBase
			t := int64(u[j+i]) - int64(lo) - borrow
			borrow = int64(hi)
			for t < 0 {
				t += int64(evalLimbBase)
				borrow++
			}
			u[j+i] = uint32(t)
		}
		t := int64(u[j+n]) - borrow
		if t < 0 {
			qhat--
			var carry uint64
			for i := range n {
				s := uint64(u[j+i]) + uint64(v[i]) + carry
				if s >= evalLimbBase {
					u[j+i] = uint32(s - evalLimbBase)
					carry = 1
				} else {
					u[j+i] = uint32(s)
					carry = 0
				}
			}
			u[j+n] = uint32(t + int64(carry))
		} else {
			u[j+n] = uint32(t)
		}
		q[j] = uint32(qhat)
	}
	remZero := true
	for i := range n {
		if u[i] != 0 {
			remZero = false
			break
		}
	}
	return evalTrimLimbs(q[:m+1]), remZero
}

func evalShiftRightDigits(r []uint32, k uint64) {
	if k == 0 || len(r) == 0 {
		return
	}
	whole := k / 9
	part := k % 9
	if whole >= uint64(len(r)) {
		clear(r)
		return
	}
	n := len(r) - int(whole)
	if part == 0 {
		copy(r, r[whole:])
		clear(r[n:])
		return
	}
	div := uint64(evalPowers[part])
	mul := uint64(evalPowers[9-part])
	for i := range n {
		lo := uint64(r[int(whole)+i]) / div
		var hi uint64
		if int(whole)+i+1 < len(r) {
			hi = (uint64(r[int(whole)+i+1]) % div) * mul
		}
		r[i] = uint32(lo + hi)
	}
	clear(r[n:])
}
