// SPDX-License-Identifier: Apache-2.0

package text

import (
	"encoding/binary"
	"io"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/internal/simd"
)

const twoDigits = "0001020304050607080910111213141516171819" +
	"2021222324252627282930313233343536373839" +
	"4041424344454647484950515253545556575859" +
	"6061626364656667686970717273747576777879" +
	"8081828384858687888990919293949596979899"

const dotTwoDigits = ".00.01.02.03.04.05.06.07.08.09.10.11.12.13.14.15.16.17.18.19" +
	".20.21.22.23.24.25.26.27.28.29.30.31.32.33.34.35.36.37.38.39" +
	".40.41.42.43.44.45.46.47.48.49.50.51.52.53.54.55.56.57.58.59" +
	".60.61.62.63.64.65.66.67.68.69.70.71.72.73.74.75.76.77.78.79" +
	".80.81.82.83.84.85.86.87.88.89.90.91.92.93.94.95.96.97.98.99"

const threeDigits = "000001002003004005006007008009010011012013014015016017018019" +
	"020021022023024025026027028029030031032033034035036037038039" +
	"040041042043044045046047048049050051052053054055056057058059" +
	"060061062063064065066067068069070071072073074075076077078079" +
	"080081082083084085086087088089090091092093094095096097098099" +
	"100101102103104105106107108109110111112113114115116117118119" +
	"120121122123124125126127128129130131132133134135136137138139" +
	"140141142143144145146147148149150151152153154155156157158159" +
	"160161162163164165166167168169170171172173174175176177178179" +
	"180181182183184185186187188189190191192193194195196197198199" +
	"200201202203204205206207208209210211212213214215216217218219" +
	"220221222223224225226227228229230231232233234235236237238239" +
	"240241242243244245246247248249250251252253254255256257258259" +
	"260261262263264265266267268269270271272273274275276277278279" +
	"280281282283284285286287288289290291292293294295296297298299" +
	"300301302303304305306307308309310311312313314315316317318319" +
	"320321322323324325326327328329330331332333334335336337338339" +
	"340341342343344345346347348349350351352353354355356357358359" +
	"360361362363364365366367368369370371372373374375376377378379" +
	"380381382383384385386387388389390391392393394395396397398399" +
	"400401402403404405406407408409410411412413414415416417418419" +
	"420421422423424425426427428429430431432433434435436437438439" +
	"440441442443444445446447448449450451452453454455456457458459" +
	"460461462463464465466467468469470471472473474475476477478479" +
	"480481482483484485486487488489490491492493494495496497498499" +
	"500501502503504505506507508509510511512513514515516517518519" +
	"520521522523524525526527528529530531532533534535536537538539" +
	"540541542543544545546547548549550551552553554555556557558559" +
	"560561562563564565566567568569570571572573574575576577578579" +
	"580581582583584585586587588589590591592593594595596597598599" +
	"600601602603604605606607608609610611612613614615616617618619" +
	"620621622623624625626627628629630631632633634635636637638639" +
	"640641642643644645646647648649650651652653654655656657658659" +
	"660661662663664665666667668669670671672673674675676677678679" +
	"680681682683684685686687688689690691692693694695696697698699" +
	"700701702703704705706707708709710711712713714715716717718719" +
	"720721722723724725726727728729730731732733734735736737738739" +
	"740741742743744745746747748749750751752753754755756757758759" +
	"760761762763764765766767768769770771772773774775776777778779" +
	"780781782783784785786787788789790791792793794795796797798799" +
	"800801802803804805806807808809810811812813814815816817818819" +
	"820821822823824825826827828829830831832833834835836837838839" +
	"840841842843844845846847848849850851852853854855856857858859" +
	"860861862863864865866867868869870871872873874875876877878879" +
	"880881882883884885886887888889890891892893894895896897898899" +
	"900901902903904905906907908909910911912913914915916917918919" +
	"920921922923924925926927928929930931932933934935936937938939" +
	"940941942943944945946947948949950951952953954955956957958959" +
	"960961962963964965966967968969970971972973974975976977978979" +
	"980981982983984985986987988989990991992993994995996997998999"

const ascii128 = "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f" +
	"\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f" +
	" !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~\x7f"

// PackEightDigits converts v < 10^8 into eight packed decimal digit values
// (0..9) in little-endian byte order, most-significant digit in byte 0.
func PackEightDigits(v uint32) uint64 {
	hi := v / 10000
	x := uint64(hi) | uint64(v-hi*10000)<<32
	q := x * 10486 >> 20 & 0x0000007f_0000007f
	y := q | (x-q*100)<<16
	t := y * 103 >> 10 & 0x000f_000f_000f_000f
	return t | (y-t*10)<<8
}

// PackEightDigitsASCII converts v < 10^8 into eight ASCII digit bytes packed
// in little-endian order (most-significant digit in byte 0).
func PackEightDigitsASCII(v uint32) uint64 {
	return PackEightDigits(v) | 0x3030_3030_3030_3030
}

// PutEightDigits writes v < 10^8 as exactly eight zero-padded ASCII digits
// into dst (len >= 8) with a single 64-bit store.
func PutEightDigits(dst []byte, v uint32) {
	binary.LittleEndian.PutUint64(dst, PackEightDigits(v)|0x3030_3030_3030_3030)
}

// PutSixteenDigits writes v < 10^16 as exactly sixteen zero-padded ASCII digits
// into dst (len >= 16), using SIMD when available.
func PutSixteenDigits(dst []byte, v uint64) {
	simd.Format16Digits(dst, v)
}

// PutEighteenDigits writes a base-10^18 limb (v < 10^18) as exactly eighteen
// zero-padded ASCII digits into dst (len >= 18).
func PutEighteenDigits(dst []byte, v uint64) {
	_ = dst[17]
	top := v / 1e16
	r := uint32(top) * 2
	dst[0], dst[1] = twoDigits[r], twoDigits[r+1]
	simd.Format16Digits(dst[2:18], v-top*1e16)
}

// PutNineteenDigits writes v < 10^19 as exactly nineteen zero-padded ASCII
// digits into dst (len >= 19).
func PutNineteenDigits(dst []byte, v uint64) {
	_ = dst[18]
	top := v / 1e16
	t := uint32(top)
	q := (t * 5243) >> 19 // exact t/100 for t < 1000
	r := (t - q*100) * 2
	dst[0] = byte('0' + q)
	dst[1], dst[2] = twoDigits[r], twoDigits[r+1]
	simd.Format16Digits(dst[3:19], v-top*1e16)
}

// putPlain16Raw formats w*10^-frac (w < 1e16, 0 <= frac <= 8) with optional
// leading '-' left-aligned into raw (len >= 24) and returns the exact byte
// count written (1..18).
func putPlain16Raw(raw *[24]byte, w uint64, frac int, neg bool) int {
	raw[0] = '-'
	p := 0
	if neg {
		p = 1
	}
	if w < 1e8 {
		zLo := PackEightDigits(uint32(w))
		asciiLo := zLo | 0x3030_3030_3030_3030
		if frac == 0 {
			lz := (bits.TrailingZeros64(zLo|(1<<56)) >> 3) & 7
			binary.LittleEndian.PutUint64(raw[p:p+8], asciiLo>>(uint(lz)*8))
			return p + 8 - lz
		}
		shift := (uint(8-frac) * 8) & 63
		mask := (uint64(1) << shift) - 1
		low8 := (asciiLo & mask) | (uint64('.') << shift) | ((asciiLo &^ mask) << 8)
		last := byte(asciiLo >> 56)
		if frac == 8 {
			raw[p] = '0'
			binary.LittleEndian.PutUint64(raw[p+1:p+9], low8)
			raw[p+9] = last
			return p + 10
		}
		lz := (bits.TrailingZeros64(zLo|(uint64(1)<<((uint(7-frac)*8)&63))) >> 3) & 7
		binary.LittleEndian.PutUint64(raw[p:p+8], low8>>(uint(lz)*8))
		raw[p+8-lz] = last
		return p + 9 - lz
	}
	hi := uint32(w / 1e8)
	lo := uint32(w - uint64(hi)*1e8)
	var hiLen int
	if hi < 1000 {
		if hi < 100 {
			if hi < 10 {
				raw[p] = byte('0' + hi)
				hiLen = 1
			} else {
				r := hi * 2
				raw[p], raw[p+1] = twoDigits[r], twoDigits[r+1]
				hiLen = 2
			}
		} else {
			r := hi * 3
			raw[p], raw[p+1], raw[p+2] = threeDigits[r], threeDigits[r+1], threeDigits[r+2]
			hiLen = 3
		}
	} else if hi < 10000 {
		q := (hi * 5243) >> 19
		r := hi - q*100
		y := uint64(q) | uint64(r)<<16
		t := (y * 103) >> 10 & 0x000f_000f
		binary.LittleEndian.PutUint32(raw[p:p+4], uint32((t|(y-t*10)<<8)|0x3030_3030))
		hiLen = 4
	} else {
		zHi := PackEightDigits(hi)
		lz := (bits.TrailingZeros64(zHi|(1<<56)) >> 3) & 7
		hiLen = 8 - lz
		binary.LittleEndian.PutUint64(raw[p:p+8], (zHi|0x3030_3030_3030_3030)>>(uint(lz)*8))
	}
	asciiLo := PackEightDigits(lo) | 0x3030_3030_3030_3030
	off := (p + hiLen) & 15
	if frac == 0 {
		binary.LittleEndian.PutUint64(raw[off:off+8], asciiLo)
		return off + 8
	}
	shift := (uint(8-frac) * 8) & 63
	mask := (uint64(1) << shift) - 1
	low8 := (asciiLo & mask) | (uint64('.') << shift) | ((asciiLo &^ mask) << 8)
	binary.LittleEndian.PutUint64(raw[off:off+8], low8)
	raw[off+8] = byte(asciiLo >> 56)
	return off + 9
}

// FormatPlain16 formats w*10^-frac (w < 1e16, 0 <= frac <= 8) with optional
// leading '-' left-aligned into dst[:n] and returns n (1..18).
func FormatPlain16(dst *[24]byte, w uint64, frac int, neg bool) int {
	return putPlain16Raw(dst, w, frac, neg)
}

// PutPlain16 formats w*10^-frac (w < 1e16, 0 <= frac <= 8) with optional
// leading '-' left-aligned into dst (len >= 24) and returns n (1..18).
func PutPlain16(dst []byte, w uint64, frac int, neg bool) int {
	return putPlain16Raw((*[24]byte)(dst[:24]), w, frac, neg)
}

// AppendPlain16 appends w*10^-frac (w < 1e16, 0 <= frac <= 8) with optional
// leading '-' to dst. When dst has at least 24 bytes of spare capacity it
// formats directly into dst with no intermediate stack buffer or nested call.
func AppendPlain16(dst []byte, w uint64, frac int, neg bool) []byte {
	cur := len(dst)
	if cap(dst)-cur < 24 {
		return appendPlain16Slow(dst, w, frac, neg)
	}
	ext := dst[:cur+24]
	raw := (*[24]byte)(ext[cur:])
	raw[0] = '-'
	p := 0
	if neg {
		p = 1
	}
	if w < 1e8 {
		zLo := PackEightDigits(uint32(w))
		asciiLo := zLo | 0x3030_3030_3030_3030
		if frac == 0 {
			lz := (bits.TrailingZeros64(zLo|(1<<56)) >> 3) & 7
			binary.LittleEndian.PutUint64(raw[p:p+8], asciiLo>>(uint(lz)*8))
			return ext[:cur+p+8-lz]
		}
		shift := (uint(8-frac) * 8) & 63
		mask := (uint64(1) << shift) - 1
		low8 := (asciiLo & mask) | (uint64('.') << shift) | ((asciiLo &^ mask) << 8)
		last := byte(asciiLo >> 56)
		if frac == 8 {
			raw[p] = '0'
			binary.LittleEndian.PutUint64(raw[p+1:p+9], low8)
			raw[p+9] = last
			return ext[:cur+p+10]
		}
		lz := (bits.TrailingZeros64(zLo|(uint64(1)<<((uint(7-frac)*8)&63))) >> 3) & 7
		binary.LittleEndian.PutUint64(raw[p:p+8], low8>>(uint(lz)*8))
		raw[p+8-lz] = last
		return ext[:cur+p+9-lz]
	}
	hi := uint32(w / 1e8)
	lo := uint32(w - uint64(hi)*1e8)
	var hiLen int
	if hi < 1000 {
		if hi < 100 {
			if hi < 10 {
				raw[p] = byte('0' + hi)
				hiLen = 1
			} else {
				r := hi * 2
				raw[p], raw[p+1] = twoDigits[r], twoDigits[r+1]
				hiLen = 2
			}
		} else {
			r := hi * 3
			raw[p], raw[p+1], raw[p+2] = threeDigits[r], threeDigits[r+1], threeDigits[r+2]
			hiLen = 3
		}
	} else if hi < 10000 {
		q := (hi * 5243) >> 19
		r := hi - q*100
		y := uint64(q) | uint64(r)<<16
		t := (y * 103) >> 10 & 0x000f_000f
		binary.LittleEndian.PutUint32(raw[p:p+4], uint32((t|(y-t*10)<<8)|0x3030_3030))
		hiLen = 4
	} else {
		zHi := PackEightDigits(hi)
		lz := (bits.TrailingZeros64(zHi|(1<<56)) >> 3) & 7
		hiLen = 8 - lz
		binary.LittleEndian.PutUint64(raw[p:p+8], (zHi|0x3030_3030_3030_3030)>>(uint(lz)*8))
	}
	asciiLo := PackEightDigits(lo) | 0x3030_3030_3030_3030
	off := (p + hiLen) & 15
	if frac == 0 {
		binary.LittleEndian.PutUint64(raw[off:off+8], asciiLo)
		return ext[:cur+off+8]
	}
	shift := (uint(8-frac) * 8) & 63
	mask := (uint64(1) << shift) - 1
	low8 := (asciiLo & mask) | (uint64('.') << shift) | ((asciiLo &^ mask) << 8)
	binary.LittleEndian.PutUint64(raw[off:off+8], low8)
	raw[off+8] = byte(asciiLo >> 56)
	return ext[:cur+off+9]
}

//go:noinline
func appendPlain16Slow(dst []byte, w uint64, frac int, neg bool) []byte {
	var b [24]byte
	n := putPlain16Raw(&b, w, frac, neg)
	cur := len(dst)
	if cap(dst)-cur < n {
		dst = slices.Grow(dst, n)
	}
	dst = dst[:cur+n]
	copy(dst[cur:], b[:n])
	return dst
}

// AppendPlain16Budget appends w*10^-frac (w < 1e16, 0 <= frac <= 8) with
// optional leading '-' to dst if maxBytes is zero or the formatted length is at
// most maxBytes. When the formatted length exceeds maxBytes, it returns dst
// unchanged and false.
func AppendPlain16Budget(dst []byte, w uint64, frac int, neg bool, maxBytes uint64) ([]byte, bool) {
	if maxBytes == 0 {
		return AppendPlain16(dst, w, frac, neg), true
	}
	var b [24]byte
	n := putPlain16Raw(&b, w, frac, neg)
	if uint64(n) > maxBytes {
		return dst, false
	}
	cur := len(dst)
	if cap(dst)-cur < n {
		dst = slices.Grow(dst, n)
	}
	dst = dst[:cur+n]
	copy(dst[cur:], b[:n])
	return dst, true
}

// WriteUint32ZeroAlloc writes v (< 10^9) to sw using constant static lookup
// strings with zero allocations.
func WriteUint32ZeroAlloc(sw io.StringWriter, v uint32) bool {
	return writeUintZeroAlloc(sw, v)
}

func writeUintZeroAlloc(sw io.StringWriter, v uint32) bool {
	if v < 1000 {
		if v < 100 {
			if v < 10 {
				_, err := sw.WriteString(ascii128['0'+v : '0'+v+1])
				return err == nil
			}
			r := v * 2
			_, err := sw.WriteString(twoDigits[r : r+2])
			return err == nil
		}
		r := v * 3
		_, err := sw.WriteString(threeDigits[r : r+3])
		return err == nil
	}
	if v < 1_000_000 {
		hi := v / 1000
		lo := v - hi*1000
		if !writeUintZeroAlloc(sw, hi) {
			return false
		}
		r := lo * 3
		_, err := sw.WriteString(threeDigits[r : r+3])
		return err == nil
	}
	hi := v / 1_000_000
	rem := v - hi*1_000_000
	mid := rem / 1000
	lo := rem - mid*1000
	if !writeUintZeroAlloc(sw, hi) {
		return false
	}
	r1 := mid * 3
	if _, err := sw.WriteString(threeDigits[r1 : r1+3]); err != nil {
		return false
	}
	r2 := lo * 3
	_, err := sw.WriteString(threeDigits[r2 : r2+3])
	return err == nil
}

// DotTwoDigits returns the static 3-byte string ".00"..".99" for frac < 100.
func DotTwoDigits(frac uint32) string {
	idx := frac * 3
	return dotTwoDigits[idx : idx+3]
}

// WriteASCIIZeroAlloc writes ASCII decimal bytes b to sw using constant static
// lookup strings so b never escapes to the heap and zero allocations occur.
// It stops on the first write error and returns false.
func WriteASCIIZeroAlloc(sw io.StringWriter, b []byte) bool {
	i := 0
	n := len(b)
	for i < n {
		c0 := b[i]
		if c0 == '.' && i+2 < n {
			d1, d2 := b[i+1]-'0', b[i+2]-'0'
			if d1 <= 9 && d2 <= 9 {
				idx := (int(d1)*10 + int(d2)) * 3
				if _, err := sw.WriteString(dotTwoDigits[idx : idx+3]); err != nil {
					return false
				}
				i += 3
				continue
			}
		}
		if d0 := c0 - '0'; d0 <= 9 {
			if i+2 < n {
				d1, d2 := b[i+1]-'0', b[i+2]-'0'
				if d1 <= 9 && d2 <= 9 {
					idx := (int(d0)*100 + int(d1)*10 + int(d2)) * 3
					if _, err := sw.WriteString(threeDigits[idx : idx+3]); err != nil {
						return false
					}
					i += 3
					continue
				}
			}
			if i+1 < n {
				if d1 := b[i+1] - '0'; d1 <= 9 {
					idx := (int(d0)*10 + int(d1)) * 2
					if _, err := sw.WriteString(twoDigits[idx : idx+2]); err != nil {
						return false
					}
					i += 2
					continue
				}
			}
		}
		if c0 < 128 {
			if _, err := sw.WriteString(ascii128[c0 : c0+1]); err != nil {
				return false
			}
		}
		i++
	}
	return true
}

func emitWord(dst []byte, end int, w uint64) int {
	i := end
	for w >= 1e8 {
		q := w / 1e8
		PutEightDigits(dst[i-8:i], uint32(w-q*1e8))
		i -= 8
		w = q
	}
	v := uint32(w)
	for v >= 100 {
		q := v / 100
		r := (v - q*100) * 2
		i -= 2
		dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
		v = q
	}
	if v >= 10 {
		r := v * 2
		i -= 2
		dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
		return i
	}
	i--
	dst[i] = byte('0' + v)
	return i
}

// AppendWord appends the unsigned base-10 text of w to dst.
func AppendWord(dst []byte, w uint64) []byte {
	var buf [20]byte
	i := emitWord(buf[:], len(buf), w)
	return append(dst, buf[i:]...)
}

// AppendUint128 appends the unsigned base-10 text of w to dst.
func AppendUint128(dst []byte, w arith.Uint128) []byte {
	if w.Hi == 0 {
		return AppendWord(dst, w.Lo)
	}
	var buf [39]byte
	q, low := arith.DivPow10Uint128(w, 19)
	PutNineteenDigits(buf[len(buf)-19:], low)
	if q.Hi == 0 {
		i := emitWord(buf[:], len(buf)-19, q.Lo)
		return append(dst, buf[i:]...)
	}
	top, mid := arith.DivPow10Uint128(q, 19)
	PutNineteenDigits(buf[len(buf)-38:len(buf)-19], mid)
	i := emitWord(buf[:], len(buf)-38, top.Lo)
	return append(dst, buf[i:]...)
}
