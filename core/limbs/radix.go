// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"encoding/binary"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

const (
	// Base-10^18 limb split leaves (must be 8 << idx for idx >= 0).
	fromWordsBaseIdx     = 0 // leaf = 8 << 0 = 8 base-10^18 limbs
	fromWordsLeaf        = 8 << fromWordsBaseIdx
	fromWordsDCThreshold = 16 // uint64 words

	toWordsBaseIdx     = 2 // leaf = 8 << 2 = 32 base-10^18 limbs
	toWordsLeaf        = 8 << toWordsBaseIdx
	toWordsDCThreshold = 32 // base-10^18 limbs

	precompPow5Levels = 6 // s = 8, 16, 32, 64, 128, 256 base-10^18 limbs

	binKaratsubaThreshold = 24
	binToom32Threshold    = 36
	binMulLowThreshold    = 48
	binMulHighThreshold   = 48
	radixStackWords       = 64
	radixArenaStack       = 512
)

// Precomputed odd powers 5^(18*s) for s = 8, 16 (levels 0..1).
// Levels 2..5 (s = 32, 64, 128, 256) reuse the nonzero tail of powBase18Data
// because 10^(18*s) = 5^(18*s) * 2^(18*s) and 18*32 = 9*64 is an exact word shift.
var pow5SmallOff = [3]int{0, 6, 17}
var pow5SmallData = [17]uint64{
	0xb664fccaf7582dc1, 0xd0589780697c4b28, 0x77b76b17c82db0c5, 0x10364e3104d31ce5,
	0x5ce2d469d373af8b, 0x0000000000005201, 0x0aff733deadd6b81, 0x83ff0d96ab383823,
	0xb1ac51bf0247c750, 0x827793bd06cf9382, 0x7d3b9e1b0df3c40f, 0x3878e1ea7426d5ff,
	0x1e4133c0338693b8, 0xe92c24304ebcf8fd, 0x8dffe6223c445197, 0x2b8d45f18e7065dd,
	0x000000001a44df83,
}

// Precomputed Barrett reciprocals floor(2^(64*(d + K + 1)) / 5^(18*s)) for
// s = 8, 16, 32, 64, 128, 256 (levels 0..5), where d = len(5^(18*s)) and
// K = LimbsToWords64Len(s) + 1. Each entry has length K + 2 words.
var inv5Off = [7]int{0, 11, 29, 62, 125, 248, 491}
var inv5Data = [491]uint64{
	0xe445f1cf254c244e, 0xfc0475fcba18724a, 0x2563d3ef3fd56cc3, 0x9168681b15434bdb,
	0x2d264caf7c2b8f3b, 0xfe824a6e20ef825c, 0x6c996871e5fe68a8, 0x9c45a98619cbb6e7,
	0x3f032fad20708f57, 0x0b23f99294bba5ae, 0x00031f2ae9b9f14e, 0x78fdd4ccf98b9cbf,
	0x4e73e14cb3ccfc05, 0x312a16ef33daeea8, 0x6e5226a47847d184, 0x320bc8abface881e,
	0xa30a17e12da11927, 0x98cc5c5ae9c26432, 0xffd6703f0932c224, 0xc3e87188c551f968,
	0xaa1657677e55e247, 0x2fbd329b71cc6796, 0x7da213b478502f41, 0x11c945c85ea3aa77,
	0xf1533de30a794372, 0x027da9d365c73531, 0x30aec32befa78253, 0x36ac5774ee367f94,
	0x00000009becce628, 0x0ee604e7cd291a0b, 0x73a33756166b61c9, 0xec763751aae4cf77,
	0x93572ac829da65d3, 0x168c8c3c3745ef8d, 0x7c4d12fa611c84e7, 0x470952b428ee78ad,
	0x281334d89e6ed456, 0x901de46d3d26e693, 0xa7535f10b130b64f, 0x2ff35e28e1378f2d,
	0x761cc07990b1d5fe, 0x9574f7ca41235518, 0x9185d166c3677a68, 0x27b292f9808b30c4,
	0x9c59e66e250a50d0, 0x5506dd0e6e80e926, 0x96c23a8b6b023111, 0x0f025f24ff1662be,
	0xb5014ada7de44e2d, 0x4aa22dec4abef0f2, 0xe4d266ee7dcfc3d6, 0x2b9735bbc3b7e436,
	0x47eefe35bf7c3aee, 0xaafc78e594222d44, 0x159173de08d63ce0, 0x4f3ac896758fe99c,
	0xb1e8afeac91bcd04, 0x20854a65b0d99911, 0x1a488ffe4b259f21, 0x82781e260e80a57c,
	0xf89cf87728496344, 0x000000000000005e, 0x3262a755db27a793, 0xd374a87d1f4a024d,
	0xd6991b198a3434cd, 0x93ab34cb7145db4f, 0xbfce340494033f05, 0x3233ffa9f9b07e73,
	0xbc8dd9d90411a2de, 0xe9d61cb9d287ced8, 0x94e85ddb1a77bebe, 0x88ea9592ac2ae513,
	0x0b49ca0b9c1ba73f, 0xc0d9852787fa8b49, 0x49d327ce1f7392dc, 0x95b908de4acfd082,
	0x3d8d4cbe6ea369b4, 0xff9626b40559e144, 0x858268852224435b, 0xb7d17242b8dbadb2,
	0xbdcb8a1a9d7b7992, 0x84e8c7e845a38d17, 0x1de8604a6677e392, 0x5eef6a287bdbdb44,
	0xd2852989991734a7, 0x803684cf21831e6b, 0x80c54e62aba87913, 0x911c62a86f56a7e2,
	0x93ce83f309f031d0, 0x94b3920ec76a7c96, 0xa9bffe45aca3163a, 0x0b3beb2ce1920227,
	0xabb17f8cc0abd8e4, 0xf2c4ea18b07d416a, 0x9e1625a488c59631, 0xe19be7df4f6f082b,
	0x94066f97d6680fcc, 0x044bf0f9e2df8bb0, 0x416f1139d8ab540d, 0xe89e672af66f3d66,
	0xfe7a655f74507ef6, 0x16fbc624da253c0b, 0x139ad19ecdbeea39, 0xb3ead5cc17ed5723,
	0x88d3102ee54c5b59, 0x067fa7a4a8a8b700, 0x4d6ce8756bf6772e, 0xb1a30d31a49a8af9,
	0x4e542bbf468e8fbe, 0xf5c711d982262a21, 0x87046b2315ee12d6, 0xd4d39a14d3f1cb15,
	0x6d66c497fab6f528, 0xb9ff4adecb1c4528, 0x958b45b05ade62a4, 0x976b8034fed19b9b,
	0x78a07e45203e3d63, 0x8cc36239cb0e8a89, 0xb4f6ddfec6e68942, 0xd94cb6c53a8fd172,
	0x13d34f7fba868850, 0xbb8ccdf7b0e0a8e0, 0x3363eb4a53603933, 0x84b6f9283653459a,
	0x000000000000233b, 0xd11404fa8cc0430b, 0xb65b080ae0381a12, 0xf75b7513c576ceee,
	0x002b7f8e05cdaabb, 0x59c5fc13b0be67fb, 0x6ce1d1d4eaed3fa1, 0x0632bf17c63cc8d7,
	0xe99744a669964dfd, 0xb46a0bd642f55b3f, 0xfeebb1bbd7fe3cb2, 0x53a945d9c28aaa99,
	0x4d1cd6b652d4d848, 0x4581d63f335e3d1c, 0x6bc91944c53f1f0c, 0xee0d6932d1dda42c,
	0xfb570e91befb4a1b, 0x690af73d0219e989, 0x60b1bd7d69d2f1a0, 0x3cbaf233ae8c330c,
	0x2fdcba8e25a8957f, 0x2679a3ec5c03a554, 0x9f811caa709f6121, 0xa1395bed79e2684f,
	0xd4161c38718b3a2f, 0xa03880340421a9b8, 0x47207955516454e4, 0x7f253912794bc34c,
	0x57f6b1f37123eb0a, 0xcf70e33e6bcbd51e, 0x8e24790367da4ecb, 0xd99ba243accf29a7,
	0x516e9dbaef235a15, 0x60fa3945ab0b856a, 0x72ab85cb39077b5b, 0xfd2fca7fc521de83,
	0x2f42793cec1978d2, 0x194315b4dd74b402, 0xf789d8032e4bcc72, 0x2754254226cf76ef,
	0xf11341c4652c91b6, 0x306ce1753a0af960, 0x39e34813b5280f1a, 0x8b8e21aceb5440f5,
	0x24ded220158e8e07, 0xa96cd9bc6be73709, 0x9e1a57e474549228, 0x19f8bdec59f2800a,
	0x0ac9f8df2294e2ff, 0xa979d9684d8c9b59, 0x0576062658c0506d, 0x0ec1bcde6c6b38ac,
	0xb7bb5507ba424c59, 0xd70a633187ac8078, 0xafeb256fa29902d2, 0x8b9dfc60df2b1009,
	0x464cfa8c298f81a3, 0xec59f59df8a09f99, 0x7620f8fef9b3f393, 0x9e9c012e1a5d5e84,
	0xeccc22b3eaed3f1b, 0xc4c47f414a074bb9, 0x8eab51b36398976d, 0xe9df24d5712aafa0,
	0x50021727badd22c1, 0xa346ebb12a1d0c86, 0xb44b43cc63c0a142, 0xde11fb858e5deb4b,
	0x476ac143d4b9c028, 0x4d138b71d962df00, 0xdeaace4f38f53d01, 0x19037d8820f96999,
	0x50aefe568738e510, 0x9ab1059c01279f8f, 0x95f2468013b8d0d0, 0x919ae39b0efdd62f,
	0x73eab78101f46c2a, 0x641877928acb0606, 0x79f3427bc44ea3e6, 0xc5448f72e28b1f29,
	0xda271aa50fff43a3, 0xb4cbbfe2b74c2da8, 0xdf52d03045afb7ad, 0x2ecbd639806d7009,
	0x92321ea9aadbdc11, 0xd569614715798c36, 0x3fc76d9a23de2683, 0xe9037f796058d330,
	0x37ed72ea3758f908, 0x259b47cb2019b06e, 0x998c6bbb4937f06a, 0xe9b39bda8505c1bf,
	0xd03729674e338112, 0x12ce63bbf65753d2, 0x3496232cf5497198, 0xc0ab280fbd5ba9a9,
	0x9af2f99845a0a5fd, 0xaf8d75f643f460db, 0xdca7a58e34851a34, 0x7d39677ffbdcd9fe,
	0x54395fbd94bddafd, 0xfaf3a15ee36c94d2, 0xa9dfecda5b0e2ee5, 0x086c1c817f336bff,
	0xe303577b443805d6, 0x587cc45008d5f2e6, 0xf652189e8da3f474, 0x03d003db9aaf5b66,
	0x6b04ec3828695c86, 0xc1f3c35a47e92f72, 0x8ddb2f0cc0dc4362, 0xa07e2cc6800a79e8,
	0xd52f88ea0de86900, 0xc34d27e9e6192f24, 0x4c80ec058e13bef6, 0xbb58baa0c3186dfa,
	0xab650fb3844dcca9, 0x31c1b7fdb28c5e5b, 0x33069a4a373cb9d3, 0xd91fe3a627b85c44,
	0x8845d3cc4f3a952f, 0x0197d861a3305efe, 0x79450b1c7f1c9d4e, 0x0000000004d95420,
	0x12756b3f600b0b37, 0xddeb161343c4f942, 0x46550c678de34d94, 0x6af363ae581d3916,
	0x5ba0e174681e2e00, 0x215f9a414c1c0930, 0xabe900c463732f89, 0x456474b058d6aef3,
	0x7f6cc6d29909a778, 0x0be7908aeae5d9ad, 0x26afabd22fa24185, 0x40b3ed8702f2ca18,
	0x7b55a9311bb41e13, 0x83f2f0e365364d64, 0xd816d5b01cd1a859, 0xe8a7fc8ba35fa4c1,
	0x4f473bdac48d4de6, 0x9b878855e17e0e93, 0xa35d0a1cfb3f1470, 0x530bf307aa60d935,
	0x72b8ccd188140038, 0xb2fce5ec33952358, 0xb7e5b43250983c10, 0x0220de5fc85fbf69,
	0xdbda4f57274f439f, 0xde67d55b7e888d87, 0x6757727a91302396, 0x2a24427b52ffde51,
	0x5e5e6e297dfe3a28, 0x7ef578b91268a500, 0x07985bc756201c4d, 0x94edac9b07523ff6,
	0xdda68ee0ac8ad25c, 0x008d5dc2f81f6510, 0x5f7887fb98c29e70, 0x78c1bd0b72a1bf4d,
	0x573825685325704d, 0xd9896da40b6267da, 0x3dfbbe18a82e952c, 0x77bb89bcd7031868,
	0xf5600234c3ec63e3, 0xe7207208a4f7b296, 0x567fd123c1a31f1c, 0x9f8b68b96f7c3fef,
	0x4df999051b13409e, 0xf1e37c44f4ec7281, 0x76a64f29b2f2df7d, 0x5be93960e69f1cce,
	0xe37434144c061a8b, 0xd2721e59dd215998, 0x1fb9e83a2b291403, 0xbae03a805fc1715d,
	0x84c0f5c333bbb7da, 0x9cf9f22aff9870ba, 0x4cc21e04297848ad, 0xa2a9709d4a1cf4c0,
	0x7422eb828cd1f322, 0x44a4f9202e2ecc3d, 0xcf2cedd481b745a3, 0xb1f740f7fa122492,
	0x70e39b1b959788f7, 0xb33d7d6380f123fc, 0x84ebb09dd983fb25, 0x9815ee676547ebe5,
	0x2be664bb066da76f, 0x8e2b434affd96e90, 0xfb2813e6f6933096, 0xe9b167010d5eba74,
	0xc8204356cb76abb4, 0x9a2a51f701f25edc, 0x9004f10d279e9317, 0x357b663fbe52d8a2,
	0x5f2dc0463c37702c, 0x5ed5af424f19928e, 0xfdbb9bd84ee6be54, 0xd43149a0f1318fb6,
	0x23e7cb52d48a9ac1, 0xfc01af19563a6d90, 0xb0af8e041aed21ab, 0x5266d8a03fcb4d15,
	0x8d582c7e795e7a6b, 0xcd3bf74820775a1f, 0x07ba735d89ab91f9, 0x234b75dde7b8cd3f,
	0xe957e096eb88a65c, 0x3ffbc56da3d2d82e, 0xf8549d6d8fa83b93, 0xf0255a891a8ae1be,
	0xc7ea3bb21a9a6d35, 0xaf908e69f4a0a64b, 0x10a8da543f4bb69b, 0x2daa907a3054a355,
	0x85fc8814dc2c22cb, 0xd0ab207a4b24f7ef, 0x1f1d2c02d85c394b, 0xd78bfc0f0a2dc099,
	0x97b6374553f86253, 0x04103f47aacd0ce8, 0x5bdb85bf9aa27310, 0x913906a563ab02c1,
	0xc9f3384d74416be7, 0x46b0547e6eb3459a, 0x33c9b29d24e557d4, 0xcb34cd8b5bb699f3,
	0x6af9c7d2ceb30e32, 0x15cc70c612570302, 0x50257e9690ec0c32, 0xd342244e5f9011d8,
	0xae3da2c521e8de0c, 0x0cd93b1d3d034f3e, 0xc65e57959acf5542, 0x9ebde5281996e4c8,
	0xd41c35bbb8b8d79f, 0xc4d339faf9a7506c, 0x966855c0ffa1f339, 0xc66135ac9a419528,
	0x7a0fd313aef7360a, 0x79d173d9791decb3, 0xaff7416156248128, 0x94c4ddc589c642e7,
	0xcf08dba1f963c4b2, 0x8b1fd6092cb5e8be, 0x7a49a8018064dd3d, 0x6283ab5bea943f0f,
	0x555e0b77ee931459, 0xab6bbac65137dfbc, 0xdd29e815dd1dd027, 0x2e3c1b4ba22569a9,
	0xc7ee018946f13423, 0xfa32785adb19de69, 0x68cbed983dd2e0d9, 0x341de8e6627ef617,
	0x9017dcdbfb72be1f, 0x6b1644c403663e66, 0xcb02006b0c5be51d, 0xa52f8674c381bb1e,
	0xff0561d9892fd523, 0x5fb0dfa9736be00d, 0x70fa25a49e3167c3, 0x79433cd7c4312a86,
	0xdaca341398a1ed60, 0x4a0226cef23ef0bc, 0x752d83fb96f106b0, 0xfde7185262e8cb62,
	0x04c038d7f505886e, 0x04abb40813128bf9, 0xc8110a372b158541, 0x87b5970e4b0dda29,
	0xbc18ad7424deefeb, 0x10be671204692107, 0x8d9a088ce4df124a, 0x3d513edaffd18bc0,
	0xf8158b23e91dea76, 0xa4036b31aaf8a2f7, 0xff7df5e73bb9704e, 0x30cb5df1b5f2a44f,
	0x2a576f4c6e56fcf3, 0xb21ccbd91288efbc, 0x3682e4ee87c7a369, 0xfe2d28b40db964a5,
	0xf68b16614c78f620, 0x85ecc60b0fc41d8c, 0x3dee1b469d130970, 0xdc4f76629bf01a31,
	0xb080f9347d6d2bce, 0xad93614f6a30fa30, 0x59e06a4ac7395167, 0x9fcc2b7b3dd7f149,
	0xcd9eb72af568cca5, 0x3361d20144507bb2, 0x487f497afe59274a, 0x01535d4c0b1b2aeb,
	0x41b1d2aad071f9e2, 0x35d2b282a6ce1016, 0xcb78227031658a04, 0x1644c8e03fee0f84,
	0xab28834d7163251b, 0x1ec9625aa51227cc, 0xedcf705461ed949a, 0x810ecabdf5d89070,
	0x1a1bf0f85ae53601, 0x93297ad3c9fdd8f0, 0x2aff3a9289048f47, 0x91160b2db74f595c,
	0x98c54c9dc073e694, 0x0fba745a0b33475b, 0xc05d890ab25bb94c, 0x47c7040bafd1265a,
	0xfebfeae1cb1105cf, 0x0f6f03b745e95310, 0xa8294edcc7336cf6, 0x7ee1ffb00f6b8d36,
	0xec199bf181c546d4, 0xee7baea149b03aba, 0xc17400baee59e90c, 0x50d99719edbc591a,
	0xc6f81cdf9d7248c9, 0x97e443521bb9db2f, 0x1bd7c2e12b51352d, 0x45159e82f53d7793,
	0xabbad80ec913df2c, 0x2e0e468479ae33fd, 0xc584da87175093ab, 0x313fd77c976d7f63,
	0x70732a0c6253e3ea, 0xf6000467135bc0b8, 0x1ca38d9b028e75ba, 0x62a4818c2b157fce,
	0xd2ed824d73e49e89, 0xa9ea17e2b5548056, 0x7498f41b40c7c818, 0x9497ba00780b0a4f,
	0x2542bd1632228d95, 0xbdf6d897266fe3b1, 0xefc8e2f24d8d45ca, 0x444fae6bd920b7f3,
	0x350945855b19d23a, 0x9d7a1c3f7a76bb2f, 0xc4cbf6ca9f7d8836, 0xc0b802c5eab250bf,
	0xa24a683d4ab6575c, 0x65eeb805ac682795, 0xfe20aabd71c2dcb1, 0xbb5b60482e8b2643,
	0x141bafb35dfc8afa, 0x52ded6d95190f10e, 0x2c1dc31de24d18a4, 0x22ff9a81f81e6015,
	0x7b6c7164687768e1, 0x69597e883a4d9006, 0xd2e8cd5cae3b6261, 0xd69f1a5d24d155a8,
	0x12a9f0835b83f07c, 0xc5c4101cc6e39684, 0x66786ef8d784da9b, 0x47f0872db89a156f,
	0x213527ffdbff2839, 0xa48fd5d0cb2626d3, 0xd6ed8e0e2e4a2b14, 0x7149248b9f30bdd4,
	0xfb09415a103730f2, 0x944835179aaefef4, 0x00178320be7d1319,
}

func precompPow5Len(level int) int {
	if level < 2 {
		return pow5SmallOff[level+1] - pow5SmallOff[level]
	}
	idx := level - 2
	return powBase18Off[idx+1] - (powBase18Off[idx] + (9 << idx))
}

func copyPrecompPow5(dst []uint64, level int) int {
	if level < 2 {
		start := pow5SmallOff[level]
		n := pow5SmallOff[level+1] - start
		for i := range n {
			dst[i] = pow5SmallData[start+i]
		}
		return n
	}
	idx := level - 2
	start := powBase18Off[idx] + (9 << idx)
	n := powBase18Off[idx+1] - start
	for i := range n {
		dst[i] = powBase18Data[start+i]
	}
	return n
}

func precompInv5Len(level int) int {
	return inv5Off[level+1] - inv5Off[level]
}

func copyPrecompInv5(dst []uint64, level int) int {
	start := inv5Off[level]
	n := inv5Off[level+1] - start
	for i := range n {
		dst[i] = inv5Data[start+i]
	}
	return n
}

// Words64ToLimbsLen returns an upper bound on the number of base-10^18 limbs
// required to represent nWords little-endian 64-bit binary words.
func Words64ToLimbsLen(nWords int) int {
	if nWords <= 0 {
		return 0
	}
	// 64 / log2(10^18) = 1.070328873... < 1.0704.
	return nWords + nWords/10000*704 + ((nWords%10000)*704+9999)/10000
}

// LimbsToWords64Len returns an upper bound on the number of 64-bit binary words
// required to represent nLimbs base-10^18 limbs: ceil(60*nLimbs/64) = ceil(15*nLimbs/16).
func LimbsToWords64Len(nLimbs int) int {
	if nLimbs <= 0 {
		return 0
	}
	return nLimbs/16*15 + (nLimbs%16*15+15)/16
}

// fromWords64Plan computes the arena layout sizes for top-down Barrett
// binary-to-decimal conversion of nWords 64-bit words.
func fromWords64Plan(nWords int) (levels, powTotal, invTotal, mulNeed, recNeed int) {
	maxLimbs := Words64ToLimbsLen(nWords)
	leaf := fromWordsLeaf
	levels = 1
	for leaf<<levels < maxLimbs {
		levels++
	}
	preAvail := precompPow5Levels - fromWordsBaseIdx
	preLevels := min(levels, preAvail)

	var powLens [32]int
	for k := range preLevels {
		plen := precompPow5Len(fromWordsBaseIdx + k)
		powLens[k] = plen
		powTotal += plen
		invTotal += precompInv5Len(fromWordsBaseIdx + k)
	}
	for k := preLevels; k < levels; k++ {
		plen := 2 * powLens[k-1]
		powLens[k] = plen
		powTotal += plen
		sk := leaf << k
		invTotal += LimbsToWords64Len(sk) + 3
	}

	// Maximum scratch needed across Barrett division steps (and Newton extension if levels > preLevels).
	for k := range levels {
		sk := leaf << k
		d := powLens[k]
		shiftBits := 18 * sk
		wordShift := shiftBits >> 6
		// Max shifted dividend words np at level k: bounded by nWords - wordShift (and by 2*sk limbs).
		maxNp := min(nWords, LimbsToWords64Len(2*sk)) - wordShift
		if maxNp < d {
			continue
		}
		mMax := min(maxNp-d+1, LimbsToWords64Len(sk)+1)
		shiftTmp := 0
		if shiftBits&63 != 0 {
			shiftTmp = maxNp
		}
		hiNeed := (mMax + 1) + binMulHighSquareScratch(mMax+1)
		loNeed := (d + 1) + binMulLowScratch(d+1, mMax)
		stepNeed := shiftTmp + max(hiNeed, loNeed)
		if stepNeed > mulNeed {
			mulNeed = stepNeed
		}
	}
	if levels > preLevels {
		// Scratch for extending pow5[k] and inv5[k] via Newton step.
		for k := preLevels; k < levels; k++ {
			sk := leaf << k
			dk := powLens[k]
			kPrev := LimbsToWords64Len(sk>>1) + 1
			kCur := LimbsToWords64Len(sk) + 1
			nPrev := kPrev + 2
			nCur := kCur + 2
			tWords := dk + kCur + 1
			sqrPowNeed := binSqrScratch(powLens[k-1])
			sqrInvNeed := 2*nPrev + binSqrScratch(nPrev)
			uNeed := (tWords + 2) + binMulScratchBound(dk, nCur)
			eMaxLen := dk + (kCur - kPrev) + 4
			if eMaxLen > tWords {
				eMaxLen = tWords
			}
			deltaNeed := (tWords + 2) + (nCur + eMaxLen) + binMulScratchBound(nCur, eMaxLen)
			refineNeed := (tWords + 2) + (nCur + eMaxLen) + (dk + 1) + binMulLowScratch(dk+1, dk+1)
			extNeed := max(sqrPowNeed, sqrInvNeed, uNeed, deltaNeed, refineNeed)
			if extNeed > mulNeed {
				mulNeed = extNeed
			}
		}
	}

	recNeed = 3*nWords + levels*12 + 8
	return levels, powTotal, invTotal, mulNeed, recNeed
}

// FromWords64ArenaLimbs returns the heap arena size in uint64 elements allocated
// by FromWords64 for nWords 64-bit words (0 when the Horner or stack path runs).
func FromWords64ArenaLimbs(nWords int) int {
	if nWords <= fromWordsDCThreshold {
		return 0
	}
	_, powTotal, invTotal, mulNeed, recNeed := fromWords64Plan(nWords)
	total := powTotal + invTotal + mulNeed + recNeed
	if total <= radixArenaStack {
		return 0
	}
	return total
}

func toWords64Plan(nLimbs int) (levels, powTotal, mulNeed, recNeed int) {
	leaf := toWordsLeaf
	levels = 1
	for leaf<<levels < nLimbs {
		levels++
	}
	preAvail := precompPow5Levels - toWordsBaseIdx
	preLevels := min(levels, preAvail)

	var powLens [32]int
	for k := range preLevels {
		plen := precompPow5Len(toWordsBaseIdx + k)
		powLens[k] = plen
		powTotal += plen
	}
	for k := preLevels; k < levels; k++ {
		plen := 2 * powLens[k-1]
		powLens[k] = plen
		powTotal += plen
		if sq := binSqrScratch(powLens[k-1]); sq > mulNeed {
			mulNeed = sq
		}
	}

	for k := range levels {
		sk := leaf << k
		var hiLimbs int
		if k == levels-1 {
			hiLimbs = nLimbs - sk
		} else {
			hiLimbs = sk
		}
		hiWords := LimbsToWords64Len(hiLimbs)
		plen := powLens[k]
		if m := binMulScratchBound(hiWords, plen); m > mulNeed {
			mulNeed = m
		}
	}
	outLen := LimbsToWords64Len(nLimbs)
	recNeed = 2*outLen + levels*6 + 8
	return levels, powTotal, mulNeed, recNeed
}

// ToWords64ArenaLimbs returns the heap arena size in uint64 elements allocated
// by ToWords64 for nLimbs base-10^18 limbs (0 when the Horner or stack path runs).
func ToWords64ArenaLimbs(nLimbs int) int {
	if nLimbs <= toWordsDCThreshold {
		return 0
	}
	_, powTotal, mulNeed, recNeed := toWords64Plan(nLimbs)
	total := powTotal + mulNeed + recNeed
	if total <= radixArenaStack {
		return 0
	}
	return total
}

// FromWords64 converts an unsigned little-endian base-2^64 magnitude words into
// little-endian base-10^18 limbs in dst (len >= Words64ToLimbsLen(len(words)))
// and returns the trimmed slice. Uses O(n^2) Horner for small inputs and
// top-down Schönhage/Barrett base-2^64 splitting above fromWordsDCThreshold words.
func FromWords64(dst, words []uint64) []uint64 {
	words = Trim(words)
	n := len(words)
	if n == 0 {
		return dst[:0]
	}
	if n <= 2 {
		return fromWords64Small(dst, words)
	}
	if n <= fromWordsDCThreshold {
		return fromWords64Horner(dst, words)
	}
	return fromWords64DC(dst, words)
}

func fromWords64Small(dst, words []uint64) []uint64 {
	if len(words) == 1 {
		v := words[0]
		if v < Base {
			dst[0] = v
			return dst[:1]
		}
		q, r := arith.DivPow10Word(v, DigitsPerLimb)
		dst[0], dst[1] = r, q
		return dst[:2]
	}
	var buf [3]uint64
	res := FromUint128(buf[:], arith.Uint128{Lo: words[0], Hi: words[1]})
	copy(dst, res)
	return dst[:len(res)]
}

func fromWords64Horner(dst, words []uint64) []uint64 {
	if len(words) == 0 {
		return dst[:0]
	}
	if len(words) <= 2 {
		return fromWords64Small(dst, words)
	}
	// Seed from the top two words via FromUint128 (avoids 2 Horner passes).
	var seedBuf [3]uint64
	seed := FromUint128(seedBuf[:], arith.Uint128{Lo: words[len(words)-2], Hi: words[len(words)-1]})
	copy(dst, seed)
	used := len(seed)
	for i := len(words) - 3; i >= 0; i-- {
		carry := words[i]
		ds := dst[:used]
		for j, p := range ds {
			q, rem := DivBase128(p, carry)
			ds[j] = rem
			carry = q
		}
		for carry != 0 {
			if carry < Base {
				dst[used] = carry
				used++
				break
			}
			q, r := arith.DivPow10Word(carry, DigitsPerLimb)
			dst[used] = r
			carry = q
			used++
		}
	}
	return Trim(dst[:used])
}

func fromWords64DC(dst, words []uint64) []uint64 {
	n := len(words)
	levels, powTotal, invTotal, mulNeed, recNeed := fromWords64Plan(n)
	total := powTotal + invTotal + mulNeed + recNeed

	var stack [radixArenaStack]uint64
	var arena []uint64
	if total <= len(stack) {
		arena = stack[:total]
	} else {
		arena = make([]uint64, total)
	}

	powData := arena[:powTotal]
	invData := arena[powTotal : powTotal+invTotal]
	mulWork := arena[powTotal+invTotal : powTotal+invTotal+mulNeed]
	recBuf := arena[powTotal+invTotal+mulNeed:]

	var powStart, powEnd [32]int
	var invStart, invEnd [32]int

	preAvail := precompPow5Levels - fromWordsBaseIdx
	preLevels := min(levels, preAvail)

	pPos := 0
	iPos := 0
	for k := range preLevels {
		plen := copyPrecompPow5(powData[pPos:], fromWordsBaseIdx+k)
		powStart[k] = pPos
		powEnd[k] = pPos + plen
		pPos += plen

		ilen := copyPrecompInv5(invData[iPos:], fromWordsBaseIdx+k)
		invStart[k] = iPos
		invEnd[k] = iPos + ilen
		iPos += ilen
	}

	// Extend power and reciprocal ladders above precomputed levels using
	// squaring and a single Newton step with exact remainder refinement.
	for k := preLevels; k < levels; k++ {
		prevP := powData[powStart[k-1]:powEnd[k-1]]
		sz := 2 * len(prevP)
		nextP := powData[pPos : pPos+sz]
		binSqr(nextP, prevP, mulWork)
		pk := Trim(nextP)
		powStart[k] = pPos
		powEnd[k] = pPos + len(pk)
		pPos += sz

		sk := fromWordsLeaf << k
		kPrev := LimbsToWords64Len(sk>>1) + 1
		kCur := LimbsToWords64Len(sk) + 1
		invLen := kCur + 2
		prevI := invData[invStart[k-1]:invEnd[k-1]]
		nextI := invData[iPos : iPos+invLen]
		extendInv5Newton(nextI, pk, prevI, len(prevP), kPrev, kCur, mulWork)
		invStart[k] = iPos
		invEnd[k] = iPos + invLen
		iPos += invLen
	}

	nOut := fromWords64Rec(dst, words, powData, powStart[:levels], powEnd[:levels], invData, invStart[:levels], invEnd[:levels], levels-1, recBuf, mulWork)
	return dst[:nOut]
}

// extendInv5Newton computes dst[:kCur+2] = floor(2^(64*(dCur+kCur+1)) / pk)
// from prevI = floor(2^(64*(dPrev+kPrev+1)) / pPrev) where pk = pPrev^2.
func extendInv5Newton(dst, pk, prevI []uint64, dPrev, kPrev, kCur int, work []uint64) {
	dCur := len(pk)
	tWords := dCur + kCur + 1
	tPrev := dPrev + kPrev + 1
	shift := 2*tPrev - tWords

	// 1. x0 = floor(prevI^2 / 2^(64*shift)) <= exact inverse.
	nPrev := len(prevI)
	iSq := work[:2*nPrev]
	binSqr(iSq, prevI, work[2*nPrev:])
	x0Src := iSq[shift:]
	clear(dst)
	copy(dst, x0Src[:min(len(dst), len(x0Src))])
	x0 := Trim(dst)

	// 2. E = 2^(64*tWords) - pk * x0 (exact, >= 0).
	uBuf := work[:tWords+2]
	clear(uBuf)
	binMul(uBuf[:dCur+len(x0)], pk, x0, work[tWords+2:])
	var borrow uint64
	for i := range tWords {
		uBuf[i], borrow = bits.Sub64(0, uBuf[i], borrow)
	}
	e := Trim(uBuf[:tWords])
	if len(e) == 0 {
		return
	}

	// 3. delta = floor((x0 * E) / 2^(64*tWords)), x1 = x0 + delta.
	prodOff := tWords + 2
	prodLen := len(x0) + len(e)
	prod := work[prodOff : prodOff+prodLen]
	binMul(prod, x0, e, work[prodOff+prodLen:])
	var delta []uint64
	if prodLen > tWords {
		delta = Trim(prod[tWords:prodLen])
		if len(delta) > 0 {
			binAddInPlaceShort(dst, delta)
		}
	}

	// 4. Exact refinement: E1 = (E - pk * delta) mod 2^(64*(dCur+1)).
	// Since 0 <= exact - x1 <= 5, E1 < 6*pk < 2^(64*(dCur+1)).
	pLo := work[prodOff : prodOff+dCur+1]
	if len(delta) > 0 {
		// Copy delta into a tiny slice? Wait: delta overlaps prod = work[prodOff:].
		// Compute binMulLow into work[prodOff+prodLen:] first, or copy delta to high end.
		// delta has length <= kCur - kPrev + 4; put pLo after prod.
		pLo = work[prodOff+prodLen : prodOff+prodLen+dCur+1]
		binMulLow(pLo, pk, delta, work[prodOff+prodLen+dCur+1:])
		var b uint64
		for i := range dCur + 1 {
			var ev uint64
			if i < len(e) {
				ev = e[i]
			}
			pLo[i], b = bits.Sub64(ev, pLo[i], b)
		}
	} else {
		clear(pLo)
		copy(pLo, e[:min(len(e), dCur+1)])
	}
	e1 := Trim(pLo)
	for binCmp(e1, pk) >= 0 {
		binSubInPlacePropagate(e1, pk)
		e1 = Trim(e1)
		binIncInPlace(dst)
	}
}

func fromWords64Rec(dst, words, powData []uint64, powStart, powEnd []int, invData []uint64, invStart, invEnd []int, maxLevel int, recBuf, mulWork []uint64) int {
	words = Trim(words)
	nx := len(words)
	if nx == 0 {
		return 0
	}
	if nx <= 2 {
		return len(fromWords64Small(dst, words))
	}
	maxLimbs := Words64ToLimbsLen(nx)
	if maxLimbs <= fromWordsLeaf {
		return len(fromWords64Horner(dst, words))
	}
	// Largest k <= maxLevel with split = fromWordsLeaf << k < maxLimbs.
	k := maxLevel
	for k > 0 && fromWordsLeaf<<k >= maxLimbs {
		k--
	}
	split := fromWordsLeaf << k
	pow5 := powData[powStart[k]:powEnd[k]]
	d := len(pow5)
	shiftBits := 18 * split
	wordShift := shiftBits >> 6
	bitShift := uint(shiftBits & 63)

	if nx <= wordShift {
		if k == 0 {
			return len(fromWords64Horner(dst, words))
		}
		return fromWords64Rec(dst, words, powData, powStart, powEnd, invData, invStart, invEnd, k-1, recBuf, mulWork)
	}

	// Shift right by 18*split bits: free slice when bitShift == 0 (all split >= 32).
	var xPrime []uint64
	work := mulWork
	if bitShift == 0 {
		xPrime = words[wordShift:]
	} else {
		np := nx - wordShift
		xpBuf := mulWork[:np]
		rshift := bitShift
		lshift := 64 - bitShift
		for i := range np - 1 {
			xpBuf[i] = words[wordShift+i]>>rshift | words[wordShift+i+1]<<lshift
		}
		xpBuf[np-1] = words[nx-1] >> rshift
		xPrime = Trim(xpBuf)
		work = mulWork[np:]
	}

	np := len(xPrime)
	if np < d || (np == d && binCmp(xPrime, pow5) < 0) {
		if k == 0 {
			return len(fromWords64Horner(dst, words))
		}
		return fromWords64Rec(dst, words, powData, powStart, powEnd, invData, invStart, invEnd, k-1, recBuf, mulWork)
	}

	// Barrett division of xPrime by pow5:
	// inv5 = floor(2^(64*(d + K + 1)) / pow5) of length K + 2.
	inv5 := invData[invStart[k]:invEnd[k]]
	invK := len(inv5) - 2
	m := np - d + 1
	// Guard-word high product: xHi = xPrime[d-2:np] (len m+1), invHi = inv5[invK-m+1:invK+2] (len m+1).
	xHi := xPrime[d-2 : np]
	invHi := inv5[invK-m+1 : invK+2]

	res := work[:m+1]
	binMulHighSquare(res, xHi, invHi, work[m+1:])

	// Place r in recBuf[:rMax] and q in recBuf[rMax:rMax+m].
	rMax := LimbsToWords64Len(split) + 1
	rBuf := recBuf[:rMax]
	qBuf := recBuf[rMax : rMax+m]
	copy(qBuf, res[1:m+1])
	q := Trim(qBuf)

	// Remainder rPrime = (xPrime - q * pow5) mod 2^(64*(d+1)).
	pLo := work[:d+1]
	binMulLow(pLo, q, pow5, work[d+1:])
	var borrow uint64
	for i := range d + 1 {
		var xv uint64
		if i < np {
			xv = xPrime[i]
		}
		pLo[i], borrow = bits.Sub64(xv, pLo[i], borrow)
	}
	rPrime := Trim(pLo)

	// At most 1..2 corrections since 0 <= qExact - q <= 2.
	for binCmp(rPrime, pow5) >= 0 {
		binSubInPlacePropagate(rPrime, pow5)
		rPrime = Trim(rPrime)
		q = binIncInto(qBuf, q)
	}

	// Reconstruct full remainder r = rPrime << shiftBits | (words mod 2^shiftBits) into rBuf.
	var r []uint64
	if bitShift == 0 {
		copy(rBuf[:wordShift], words[:wordShift])
		copy(rBuf[wordShift:wordShift+len(rPrime)], rPrime)
		r = Trim(rBuf[:wordShift+len(rPrime)])
	} else {
		copy(rBuf[:wordShift], words[:wordShift])
		lowMask := (uint64(1) << bitShift) - 1
		carry := words[wordShift] & lowMask
		rshift := 64 - bitShift
		for i, v := range rPrime {
			rBuf[wordShift+i] = v<<bitShift | carry
			carry = v >> rshift
		}
		rLen := wordShift + len(rPrime)
		if carry != 0 {
			rBuf[rLen] = carry
			rLen++
		}
		r = Trim(rBuf[:rLen])
	}

	// Convert high part q into dst[split:] (q stays live during this call, then dies).
	var hiLen int
	if k == 0 {
		hiLen = len(fromWords64Horner(dst[split:], q))
	} else {
		hiLen = fromWords64Rec(dst[split:], q, powData, powStart, powEnd, invData, invStart, invEnd, k-1, recBuf[rMax+len(q):], mulWork)
	}

	// Convert low part r into dst[:split], reusing recBuf[len(r):] (q is now dead).
	var loLen int
	if len(r) > 0 {
		if k == 0 {
			loLen = len(fromWords64Horner(dst[:split], r))
		} else {
			loLen = fromWords64Rec(dst[:split], r, powData, powStart, powEnd, invData, invStart, invEnd, k-1, recBuf[len(r):], mulWork)
		}
	}
	if hiLen == 0 {
		return loLen
	}
	if loLen < split {
		clear(dst[loLen:split])
	}
	return split + hiLen
}

// ToWords64 converts little-endian base-10^18 limbs s into little-endian
// base-2^64 binary words in dst (len >= LimbsToWords64Len(len(s))) and returns
// the trimmed slice. Uses O(n^2) Horner for small inputs and divide-and-conquer
// binary splitting in base 2^64 above toWordsDCThreshold limbs.
func ToWords64(dst, s []uint64) []uint64 {
	s = Trim(s)
	n := len(s)
	if n == 0 {
		return dst[:0]
	}
	if n <= toWordsDCThreshold {
		return toWords64Horner(dst, s)
	}
	return toWords64DC(dst, s)
}

func toWords64Horner(dst, s []uint64) []uint64 {
	n := len(s)
	if n == 0 {
		return dst[:0]
	}
	if n == 1 {
		dst[0] = s[0]
		return dst[:1]
	}
	// Seed from the top 2 limbs directly.
	hi, lo := bits.Mul64(s[n-1], Base)
	var c uint64
	dst[0], c = bits.Add64(lo, s[n-2], 0)
	hi, _ = bits.Add64(hi, 0, c)
	used := 1
	if hi != 0 {
		dst[1] = hi
		used = 2
	}
	for i := n - 3; i >= 0; i-- {
		carry := s[i]
		ws := dst[:used]
		j := 0
		for ; j+3 < used; j += 4 {
			w := ws[j : j+4]
			h0, l0 := bits.Mul64(w[0], Base)
			var c0 uint64
			w[0], c0 = bits.Add64(l0, carry, 0)
			carry, _ = bits.Add64(h0, 0, c0)

			h1, l1 := bits.Mul64(w[1], Base)
			var c1 uint64
			w[1], c1 = bits.Add64(l1, carry, 0)
			carry, _ = bits.Add64(h1, 0, c1)

			h2, l2 := bits.Mul64(w[2], Base)
			var c2 uint64
			w[2], c2 = bits.Add64(l2, carry, 0)
			carry, _ = bits.Add64(h2, 0, c2)

			h3, l3 := bits.Mul64(w[3], Base)
			var c3 uint64
			w[3], c3 = bits.Add64(l3, carry, 0)
			carry, _ = bits.Add64(h3, 0, c3)
		}
		for ; j < used; j++ {
			hi, lo := bits.Mul64(ws[j], Base)
			var c uint64
			ws[j], c = bits.Add64(lo, carry, 0)
			carry, _ = bits.Add64(hi, 0, c)
		}
		if carry != 0 {
			dst[used] = carry
			used++
		}
	}
	return Trim(dst[:used])
}

func toWords64DC(dst, s []uint64) []uint64 {
	n := len(s)
	levels, powTotal, mulNeed, recNeed := toWords64Plan(n)
	total := powTotal + mulNeed + recNeed

	var stack [radixArenaStack]uint64
	var arena []uint64
	if total <= len(stack) {
		arena = stack[:total]
	} else {
		arena = make([]uint64, total)
	}

	powData := arena[:powTotal]
	mulWork := arena[powTotal : powTotal+mulNeed]
	recBuf := arena[powTotal+mulNeed:]

	var powStart, powEnd [32]int
	preAvail := precompPow5Levels - toWordsBaseIdx
	preLevels := min(levels, preAvail)

	pos := 0
	for k := range preLevels {
		plen := copyPrecompPow5(powData[pos:], toWordsBaseIdx+k)
		powStart[k] = pos
		powEnd[k] = pos + plen
		pos += plen
	}
	for k := preLevels; k < levels; k++ {
		prev := powData[powStart[k-1]:powEnd[k-1]]
		sz := 2 * len(prev)
		next := powData[pos : pos+sz]
		binSqr(next, prev, mulWork)
		trimmed := Trim(next)
		powStart[k] = pos
		powEnd[k] = pos + len(trimmed)
		pos += sz
	}

	nOut := toWords64Rec(dst, s, powData, powStart[:levels], powEnd[:levels], toWordsLeaf, recBuf, mulWork)
	return dst[:nOut]
}

func toWords64Rec(dst, s, powData []uint64, powStart, powEnd []int, leaf int, recBuf, mulWork []uint64) int {
	s = Trim(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n <= leaf {
		return len(toWords64Horner(dst, s))
	}
	k := 0
	for k+1 < len(powStart) && leaf<<(k+1) < n {
		k++
	}
	split := leaf << k
	loWords := LimbsToWords64Len(split)
	hiMaxWords := LimbsToWords64Len(n - split)
	pow5 := powData[powStart[k]:powEnd[k]]
	shiftBits := 18 * split
	wordShift := shiftBits >> 6
	bitShift := uint(shiftBits & 63)

	loLen := toWords64Rec(dst[:loWords], s[:split], powData, powStart, powEnd, leaf, recBuf, mulWork)

	hiBuf := recBuf[:hiMaxWords]
	hiLen := toWords64Rec(hiBuf, s[split:], powData, powStart, powEnd, leaf, recBuf[hiMaxWords:], mulWork)
	if hiLen == 0 {
		return loLen
	}
	hi := hiBuf[:hiLen]

	// Compute prod = hi * 5^(18*split) (30% shorter than hi * 10^(18*split)).
	prodLen := len(hi) + len(pow5)
	prodBuf := recBuf[hiMaxWords : hiMaxWords+prodLen+1]
	binMul(prodBuf[:prodLen], hi, pow5, mulWork)
	prod := Trim(prodBuf[:prodLen])
	if len(prod) == 0 {
		return loLen
	}

	// Shift prod left by bitShift if split < 32 (for split >= 32, bitShift == 0).
	if bitShift != 0 {
		rshift := 64 - bitShift
		var carry uint64
		for i, v := range prod {
			prodBuf[i] = v<<bitShift | carry
			carry = v >> rshift
		}
		if carry != 0 {
			prodBuf[len(prod)] = carry
			prod = prodBuf[:len(prod)+1]
		}
	}

	// Add prod * 2^(64*wordShift) into dst[:loLen].
	// dst[:min(loLen, wordShift)] is untouched!
	if loLen <= wordShift {
		clear(dst[loLen:wordShift])
		copy(dst[wordShift:wordShift+len(prod)], prod)
		return wordShift + len(prod)
	}
	hiLo := dst[wordShift:loLen]
	if len(prod) >= len(hiLo) {
		c := binAddInPlaceShort(prod, hiLo)
		copy(dst[wordShift:wordShift+len(prod)], prod)
		if c != 0 {
			dst[wordShift+len(prod)] = c
			return wordShift + len(prod) + 1
		}
		return wordShift + len(Trim(dst[wordShift:wordShift+len(prod)]))
	}
	c := binAddInPlaceShort(hiLo, prod)
	if c != 0 {
		dst[loLen] = c
		return loLen + 1
	}
	return len(Trim(dst[:loLen]))
}

// FromBigEndianBytes converts an unsigned big-endian byte magnitude src into
// little-endian base-10^18 limbs in dst (which must be large enough to hold
// the result) and returns the trimmed slice.
func FromBigEndianBytes(dst []uint64, src []byte) []uint64 {
	for len(src) > 0 && src[0] == 0 {
		src = src[1:]
	}
	if len(src) == 0 {
		return dst[:0]
	}
	nWords := (len(src) + 7) / 8
	var stack [radixStackWords]uint64
	var words []uint64
	if nWords <= len(stack) {
		words = stack[:nWords]
	} else {
		words = make([]uint64, nWords)
	}
	rem := len(src) % 8
	wi := nWords - 1
	pos := 0
	if rem > 0 {
		var lead uint64
		for range rem {
			lead = lead<<8 | uint64(src[pos])
			pos++
		}
		words[wi] = lead
		wi--
	}
	for ; pos < len(src); pos += 8 {
		words[wi] = binary.BigEndian.Uint64(src[pos : pos+8])
		wi--
	}
	return FromWords64(dst, words)
}

// AppendBigEndianBytes appends the minimal big-endian binary magnitude of
// little-endian base-10^18 limbs s to dst (nothing appended for zero).
func AppendBigEndianBytes(dst []byte, s []uint64) []byte {
	s = Trim(s)
	if len(s) == 0 {
		return dst
	}
	nWords := LimbsToWords64Len(len(s))
	var stack [radixStackWords]uint64
	var buf []uint64
	if nWords <= len(stack) {
		buf = stack[:nWords]
	} else {
		buf = make([]uint64, nWords)
	}
	words := ToWords64(buf, s)
	if len(words) == 0 {
		return dst
	}
	top := words[len(words)-1]
	var topBytes [8]byte
	binary.BigEndian.PutUint64(topBytes[:], top)
	start := 0
	for start < 7 && topBytes[start] == 0 {
		start++
	}
	dst = append(dst, topBytes[start:]...)
	for i := len(words) - 2; i >= 0; i-- {
		dst = binary.BigEndian.AppendUint64(dst, words[i])
	}
	return dst
}

// AppendLittleEndianBytes appends the minimal little-endian binary magnitude
// of little-endian base-10^18 limbs s to dst.
func AppendLittleEndianBytes(dst []byte, s []uint64) []byte {
	s = Trim(s)
	if len(s) == 0 {
		return dst
	}
	nWords := LimbsToWords64Len(len(s))
	var stack [radixStackWords]uint64
	var buf []uint64
	if nWords <= len(stack) {
		buf = stack[:nWords]
	} else {
		buf = make([]uint64, nWords)
	}
	words := ToWords64(buf, s)
	if len(words) == 0 {
		return dst
	}
	start := len(dst)
	for _, w := range words {
		dst = binary.LittleEndian.AppendUint64(dst, w)
	}
	for len(dst) > start && dst[len(dst)-1] == 0 {
		dst = dst[:len(dst)-1]
	}
	return dst
}

// --- Base-2^64 multiplication, squaring, and short products ---

func useToom32(na, nb int) bool {
	// na >= nb; Toom-32 splits na into 3 chunks and nb into 2 chunks.
	if nb < binToom32Threshold || na <= nb+1 {
		return false
	}
	if 4*na < 5*nb || 4*na > 7*nb {
		return false
	}
	k := max((na+2)/3, (nb+1)/2)
	return 2*k < na && k < nb
}

// binMulScratchBound returns an O(1) upper bound on binMulScratch(a, b) for
// all 0 <= a <= maxA and 0 <= b <= maxB.
func binMulScratchBound(maxA, maxB int) int {
	short := min(maxA, maxB)
	if short < binKaratsubaThreshold {
		return 0
	}
	return 4*short + binKaratsubaScratch(short)
}

func binMulScratch(na, nb int) int {
	if na > nb {
		na, nb = nb, na
	}
	if na < binKaratsubaThreshold {
		return 0
	}
	if na == nb {
		return binKaratsubaScratch(na)
	}
	if useToom32(nb, na) {
		k := max((nb+2)/3, (na+1)/2)
		return 7*k + 2 + max(binKaratsubaScratch(k), binMulScratch(nb-2*k, na-k))
	}
	rem := nb % na
	return 2*na + max(binKaratsubaScratch(na), binMulScratch(rem, na))
}

func binKaratsubaScratch(n int) int {
	if n < binKaratsubaThreshold {
		return 0
	}
	hiLen := (n + 1) / 2
	return 4*hiLen + 1 + binKaratsubaScratch(hiLen)
}

func binSqrScratch(n int) int {
	if n < binKaratsubaThreshold {
		return 0
	}
	hiLen := (n + 1) / 2
	return 3*hiLen + 1 + binSqrScratch(hiLen)
}

func binMulLowScratch(k, maxShort int) int {
	if k <= binMulLowThreshold || maxShort < binKaratsubaThreshold {
		return 0
	}
	l := (7*k + 5) / 10
	h := k - l
	sFull := 2*l + binMulScratchBound(min(maxShort, l), l)
	sRec := h + binMulLowScratch(h, min(maxShort, h))
	return max(sFull, sRec)
}

func binMulHighSquareScratch(m int) int {
	if m <= binMulHighThreshold {
		return 0
	}
	h := (7*m + 5) / 10
	l := m - h
	sFull := 2*h + binKaratsubaScratch(h)
	sRec := l + binMulHighSquareScratch(l)
	return max(sFull, sRec)
}

func binMul(dst, a, b, work []uint64) {
	if len(a) > len(b) {
		a, b = b, a
	}
	na, nb := len(a), len(b)
	dst = dst[:na+nb]
	if na == 0 {
		clear(dst)
		return
	}
	if na < binKaratsubaThreshold {
		binMulSchoolbook(dst, a, b)
		return
	}
	if na == nb {
		binKaratsuba(dst, a, b, work)
		return
	}
	if useToom32(nb, na) {
		binToom32(dst, b, a, work)
		return
	}
	clear(dst)
	tmp := work[:2*na]
	sub := work[2*na:]
	off := 0
	for ; off+na <= nb; off += na {
		binKaratsuba(tmp, a, b[off:off+na], sub)
		binAddAtOffset(dst, off, tmp)
	}
	if rem := nb - off; rem > 0 {
		if rem >= binKaratsubaThreshold {
			binMul(tmp[:na+rem], b[off:], a, sub)
		} else {
			binMulSchoolbook(tmp[:na+rem], b[off:], a)
		}
		binAddAtOffset(dst, off, tmp[:na+rem])
	}
}

// binToom32 computes dst[:len(a)+len(b)] = a * b using 4-point Toom-32
// (evaluating at {0, 1, -1, inf}) for 3:2 aspect ratio inputs (len(a) > len(b)).
func binToom32(dst, a, b, work []uint64) {
	na, nb := len(a), len(b)
	k := max((na+2)/3, (nb+1)/2)
	a0, a1, a2 := a[:k], a[k:2*k], a[2*k:]
	b0, b1 := b[:k], b[k:]
	dst = dst[:na+nb]

	v1 := work[:2*k+1]
	vm1 := work[2*k+1 : 4*k+2]
	p0 := work[4*k+2 : 5*k+2]
	p1 := work[5*k+2 : 6*k+2]
	q1 := work[6*k+2 : 7*k+2]
	sub := work[7*k+2:]

	// v0 = a0 * b0 directly into dst[:2*k].
	binKaratsuba(dst[:2*k], a0, b0, sub)
	// Clear gap dst[2*k:3*k] and write v_inf = a2 * b1 directly into dst[3*k:na+nb].
	clear(dst[2*k : 3*k])
	vInf := dst[3*k : na+nb]
	binMul(vInf, a2, b1, sub)

	// Evaluate at +1: p0 = a0 + a2, p1 = p0 + a1, q1 = b0 + b1.
	p0c := binAddShort(p0, a0, a2)
	p1c := p0c + binAddEq(p1, p0, a1)
	q1c := binAddShort(q1, b0, b1)
	binMulWithTop(v1, p1, q1, p1c, q1c, sub)

	// Evaluate at -1: pm1 = p0 - a1, qm1 = b0 - b1.
	pm1c, pm1Neg := binSignedSubEq(p1, p0, p0c, a1)
	qm1Neg := binSignedSubShort(q1, b0, b1)
	binMulWithTop(vm1, p1, q1, pm1c, 0, sub)
	vm1Neg := pm1Neg != qm1Neg

	// Interpolate:
	//   c2 = (v1 + v_{-1})/2 - v0
	//   c1 = (v1 - v_{-1})/2 - v_inf
	// Reuse v1 for sum/2 and vm1 for diff/2.
	if !vm1Neg {
		// sum = v1 + vm1, diff = v1 - vm1 (both even and >= 0).
		binAddSubHalf(v1, vm1)
		// v1 now holds (v1+vm1)/2, vm1 holds (v1-vm1)/2.
		binSubInPlacePropagate(v1, dst[:2*k])
		binSubInPlacePropagate(vm1, vInf)
		binAddAtOffset(dst, k, Trim(vm1))
		binAddAtOffset(dst, 2*k, Trim(v1))
	} else {
		// v_{-1} = -vm1, so (v1 + v_{-1})/2 = (v1 - vm1)/2, (v1 - v_{-1})/2 = (v1 + vm1)/2.
		binAddSubHalf(v1, vm1)
		// v1 now holds (v1+|vm1|)/2, vm1 holds (v1-|vm1|)/2.
		binSubInPlacePropagate(vm1, dst[:2*k])
		binSubInPlacePropagate(v1, vInf)
		binAddAtOffset(dst, k, Trim(v1))
		binAddAtOffset(dst, 2*k, Trim(vm1))
	}
}

// binAddSubHalf replaces (a, b) with ((a+b)>>1, (a-b)>>1) for a >= b, a+b even.
// Both slices have the same length n and a+b < 2^(64*n).
func binAddSubHalf(a, b []uint64) {
	n := len(a)
	var ca, cb uint64
	for i := range n {
		av, bv := a[i], b[i]
		s, c1 := bits.Add64(av, bv, ca)
		d, c2 := bits.Sub64(av, bv, cb)
		a[i], ca = s, c1
		b[i], cb = d, c2
	}
	// Right shift both by 1 bit.
	var ra, rb uint64
	for i := n - 1; i >= 0; i-- {
		av, bv := a[i], b[i]
		a[i] = av>>1 | ra<<63
		ra = av & 1
		b[i] = bv>>1 | rb<<63
		rb = bv & 1
	}
}

func binAddEq(dst, a, b []uint64) uint64 {
	n := len(a)
	dst = dst[:n]
	b = b[:n]
	var c uint64
	for i, av := range a {
		dst[i], c = bits.Add64(av, b[i], c)
	}
	return c
}

func binAddShort(dst, a, b []uint64) uint64 {
	// len(a) >= len(b), len(dst) == len(a).
	nb := len(b)
	var c uint64
	for i, bv := range b {
		dst[i], c = bits.Add64(a[i], bv, c)
	}
	for i := nb; i < len(a); i++ {
		dst[i], c = bits.Add64(a[i], 0, c)
	}
	return c
}

// binSignedSubEq computes | (a + ac*B^k) - b | into (dst, topC) and returns sign.
func binSignedSubEq(dst, a []uint64, ac uint64, b []uint64) (top uint64, neg bool) {
	k := len(a)
	var borrow uint64
	for i := range k {
		dst[i], borrow = bits.Sub64(a[i], b[i], borrow)
	}
	if ac >= borrow {
		return ac - borrow, false
	}
	// ac == 0 && borrow == 1: result is negative, compute b - a.
	var bw uint64
	for i := range k {
		dst[i], bw = bits.Sub64(b[i], a[i], bw)
	}
	return 0, true
}

// binSignedSubShort computes |a - b| into dst (len(a) >= len(b)) and returns sign.
func binSignedSubShort(dst, a, b []uint64) bool {
	k := len(a)
	nb := len(b)
	var borrow uint64
	for i := range nb {
		dst[i], borrow = bits.Sub64(a[i], b[i], borrow)
	}
	for i := nb; i < k; i++ {
		dst[i], borrow = bits.Sub64(a[i], 0, borrow)
	}
	if borrow == 0 {
		return false
	}
	var bw uint64
	for i := range nb {
		dst[i], bw = bits.Sub64(b[i], a[i], bw)
	}
	for i := nb; i < k; i++ {
		dst[i], bw = bits.Sub64(0, a[i], bw)
	}
	return true
}

// binMulWithTop computes dst[:2*k+1] = (a + ac*B^k) * (b + bc*B^k) for len(a)==len(b)==k.
func binMulWithTop(dst, a, b []uint64, ac, bc uint64, work []uint64) {
	k := len(a)
	binKaratsuba(dst[:2*k], a, b, work)
	top := ac * bc
	if ac != 0 {
		if ac == 1 {
			top += binAddInPlace(dst[k:2*k], b)
		} else {
			top += binAddMulSmall(dst[k:2*k], b, ac)
		}
	}
	if bc != 0 {
		if bc == 1 {
			top += binAddInPlace(dst[k:2*k], a)
		} else {
			top += binAddMulSmall(dst[k:2*k], a, bc)
		}
	}
	dst[2*k] = top
}

func binAddMulSmall(dst, src []uint64, m uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var carry uint64
	for i, sv := range src {
		hi, lo := bits.Mul64(sv, m)
		var c1, c2 uint64
		lo, c1 = bits.Add64(lo, dst[i], 0)
		lo, c2 = bits.Add64(lo, carry, 0)
		dst[i] = lo
		carry = hi + c1 + c2
	}
	return carry
}

// binMulSchoolbook computes dst[:na+nb] = a * b using first-row direct write
// and 4x-unrolled row-major ADCQ multiply-accumulate loops with zero register spills.
func binMulSchoolbook(dst, a, b []uint64) {
	if len(a) > len(b) {
		a, b = b, a
	}
	na, nb := len(a), len(b)
	dst = dst[:na+nb]
	if na == 0 {
		clear(dst)
		return
	}
	dst[nb] = binMulWord(dst[:nb], b, a[0])
	for i := 1; i < na; i++ {
		dst[i+nb] = binAddMulWord(dst[i:i+nb], b, a[i])
	}
}

// binMulWord computes dst[:n] = b[:n] * m and returns the carry-out word.
func binMulWord(dst, b []uint64, m uint64) uint64 {
	n := len(b)
	dst = dst[:n]
	var carry uint64
	j := 0
	for ; j+3 < n; j += 4 {
		bs := b[j : j+4]
		ds := dst[j : j+4]

		h0, l0 := bits.Mul64(bs[0], m)
		var c0 uint64
		ds[0], c0 = bits.Add64(l0, carry, 0)
		carry, _ = bits.Add64(h0, 0, c0)

		h1, l1 := bits.Mul64(bs[1], m)
		var c1 uint64
		ds[1], c1 = bits.Add64(l1, carry, 0)
		carry, _ = bits.Add64(h1, 0, c1)

		h2, l2 := bits.Mul64(bs[2], m)
		var c2 uint64
		ds[2], c2 = bits.Add64(l2, carry, 0)
		carry, _ = bits.Add64(h2, 0, c2)

		h3, l3 := bits.Mul64(bs[3], m)
		var c3 uint64
		ds[3], c3 = bits.Add64(l3, carry, 0)
		carry, _ = bits.Add64(h3, 0, c3)
	}
	for ; j < n; j++ {
		hi, lo := bits.Mul64(b[j], m)
		var c uint64
		dst[j], c = bits.Add64(lo, carry, 0)
		carry, _ = bits.Add64(hi, 0, c)
	}
	return carry
}

// binAddMulWord computes dst[:n] += b[:n] * m and returns the carry-out word.
func binAddMulWord(dst, b []uint64, m uint64) uint64 {
	n := len(b)
	dst = dst[:n]
	var carry uint64
	j := 0
	for ; j+3 < n; j += 4 {
		bs := b[j : j+4]
		ds := dst[j : j+4]

		h0, l0 := bits.Mul64(bs[0], m)
		l0, c0 := bits.Add64(l0, ds[0], 0)
		h0, _ = bits.Add64(h0, 0, c0)
		ds[0], c0 = bits.Add64(l0, carry, 0)
		carry, _ = bits.Add64(h0, 0, c0)

		h1, l1 := bits.Mul64(bs[1], m)
		l1, c1 := bits.Add64(l1, ds[1], 0)
		h1, _ = bits.Add64(h1, 0, c1)
		ds[1], c1 = bits.Add64(l1, carry, 0)
		carry, _ = bits.Add64(h1, 0, c1)

		h2, l2 := bits.Mul64(bs[2], m)
		l2, c2 := bits.Add64(l2, ds[2], 0)
		h2, _ = bits.Add64(h2, 0, c2)
		ds[2], c2 = bits.Add64(l2, carry, 0)
		carry, _ = bits.Add64(h2, 0, c2)

		h3, l3 := bits.Mul64(bs[3], m)
		l3, c3 := bits.Add64(l3, ds[3], 0)
		h3, _ = bits.Add64(h3, 0, c3)
		ds[3], c3 = bits.Add64(l3, carry, 0)
		carry, _ = bits.Add64(h3, 0, c3)
	}
	for ; j < n; j++ {
		hi, lo := bits.Mul64(b[j], m)
		lo, c := bits.Add64(lo, dst[j], 0)
		hi, _ = bits.Add64(hi, 0, c)
		dst[j], c = bits.Add64(lo, carry, 0)
		carry, _ = bits.Add64(hi, 0, c)
	}
	return carry
}

// binMulLow computes dst[:k] = (a * b) mod 2^(64*k) exactly using Mulders'
// short-product recursion.
func binMulLow(dst, a, b, work []uint64) {
	k := len(dst)
	if k == 0 {
		return
	}
	if len(a) > k {
		a = a[:k]
	}
	if len(b) > k {
		b = b[:k]
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	na, nb := len(a), len(b)
	if na == 0 {
		clear(dst)
		return
	}
	if na+nb <= k {
		binMul(dst[:na+nb], a, b, work)
		if na+nb < k {
			clear(dst[na+nb:])
		}
		return
	}
	if k <= binMulLowThreshold || na < binKaratsubaThreshold {
		binMulLowSchoolbook(dst, a, b)
		return
	}
	l := (7*k + 5) / 10
	h := k - l

	a0 := a[:min(na, l)]
	b0 := b[:min(nb, l)]
	p := work[:len(a0)+len(b0)]
	binMul(p, a0, b0, work[2*l:])
	if len(p) >= k {
		copy(dst, p[:k])
	} else {
		copy(dst, p)
		clear(dst[len(p):])
	}

	if na > l {
		t := work[:h]
		binMulLow(t, a[l:], b0[:min(len(b0), h)], work[h:])
		binAddAtOffsetMod(dst, l, t)
	}
	if nb > l {
		t := work[:h]
		binMulLow(t, a0[:min(len(a0), h)], b[l:], work[h:])
		binAddAtOffsetMod(dst, l, t)
	}
}

func binMulLowSchoolbook(dst, a, b []uint64) {
	k := len(dst)
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		clear(dst)
		return
	}
	// First row directly without clear.
	lim0 := min(nb, k)
	c0 := binMulWord(dst[:lim0], b[:lim0], a[0])
	if lim0 < k {
		dst[lim0] = c0
		if lim0+1 < k {
			clear(dst[lim0+1:])
		}
	}
	for i := 1; i < na; i++ {
		lim := min(nb, k-i)
		c := binAddMulWord(dst[i:i+lim], b[:lim], a[i])
		if i+lim < k {
			dst[i+lim] += c
		}
	}
}

// binMulHighSquare writes an underestimate of floor((a * b) / 2^(64*m)) into
// dst[:m] for len(a) == len(b) == m >= 1, with error << 2^64 ULPs (<= 2 at leaf).
func binMulHighSquare(dst, a, b, work []uint64) {
	m := len(a)
	if m <= binMulHighThreshold {
		binMulHighComba(dst[:m], a, b)
		return
	}
	h := (7*m + 5) / 10
	l := m - h
	a0, a1 := a[:l], a[l:]
	b0, b1 := b[:l], b[l:]

	p := work[:2*h]
	binKaratsuba(p, a1, b1, work[2*h:])
	copy(dst[:m], p[h-l:2*h])

	t := work[:l]
	sub := work[l:]
	binMulHighSquare(t, a1[h-l:], b0, sub)
	binAddInPlaceShort(dst[:m], t)

	binMulHighSquare(t, a0, b1[h-l:], sub)
	binAddInPlaceShort(dst[:m], t)
}

func binMulHighComba(dst, a, b []uint64) {
	m := len(a)
	dst = dst[:m]
	if m == 1 {
		hi, _ := bits.Mul64(a[0], b[0])
		dst[0] = hi
		return
	}
	// Row-major upper-triangle accumulation starting at column m-2 using
	// 4x-unrolled ADCQ binAddMulWord. buf[0..m+1] holds columns m-2..2*m-1.
	var buf [binMulHighThreshold + 2]uint64
	out := buf[:m+2]
	// i = 0: a[0] * b[m-2 : m] -> out[0:3]
	out[2] = binMulWord(out[:2], b[m-2:m], a[0])
	for i := 1; i < m; i++ {
		jStart := max(0, m-2-i)
		cnt := m - jStart
		off := i + jStart - (m - 2)
		out[off+cnt] = binAddMulWord(out[off:off+cnt], b[jStart:m], a[i])
	}
	copy(dst, out[2:m+2])
}

func binSqr(dst, a, work []uint64) {
	n := len(a)
	dst = dst[:2*n]
	if n == 0 {
		return
	}
	if n < binKaratsubaThreshold {
		binSqrSchoolbook(dst, a)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	binSqr(z0, a0, work)
	binSqr(z2, a1, work)

	sa := work[:hiLen]
	p := work[hiLen : 3*hiLen+1]
	sub := work[3*hiLen+1:]

	ca := binAddSplit(sa, a0, a1)
	binSqr(p[:2*hiLen], sa, sub)
	p[2*hiLen] = 0
	if ca != 0 {
		c := binAddInPlace(p[hiLen:2*hiLen], sa)
		c += binAddInPlace(p[hiLen:2*hiLen], sa)
		p[2*hiLen] += c + 1
	}
	binSubInPlacePropagate(p, z0)
	p[2*hiLen] -= binSubInPlace(p[:2*hiLen], z2)
	binAddAtOffset(dst, m, p)
}

func binSqrSchoolbook(dst, a []uint64) {
	n := len(a)
	dst = dst[:2*n]
	clear(dst)
	for i := range n - 1 {
		ai := a[i]
		var carry uint64
		row := dst[2*i+1 : i+n]
		bs := a[i+1 : n]
		row = row[:len(bs)]
		for j, bj := range bs {
			hi, lo := bits.Mul64(ai, bj)
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, row[j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			row[j] = lo
			carry = hi + c1 + c2
		}
		dst[i+n] = carry
	}
	var c uint64
	for i, v := range dst {
		dst[i] = v<<1 | c
		c = v >> 63
	}
	var carry uint64
	for i, ai := range a {
		hi, lo := bits.Mul64(ai, ai)
		var c1, c2 uint64
		lo, c1 = bits.Add64(lo, carry, 0)
		hi += c1
		dst[2*i], c2 = bits.Add64(dst[2*i], lo, 0)
		dst[2*i+1], carry = bits.Add64(dst[2*i+1], hi, c2)
	}
}

func binKaratsuba(dst, a, b, work []uint64) {
	n := len(a)
	if n < binKaratsubaThreshold {
		binMulSchoolbook(dst[:2*n], a, b)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	b0, b1 := b[:m], b[m:]
	dst = dst[:2*n]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	binKaratsuba(z0, a0, b0, work)
	binKaratsuba(z2, a1, b1, work)

	sa := work[:hiLen]
	sb := work[hiLen : 2*hiLen]
	p := work[2*hiLen : 4*hiLen+1]
	sub := work[4*hiLen+1:]

	ca := binAddSplit(sa, a0, a1)
	cb := binAddSplit(sb, b0, b1)
	binKaratsuba(p[:2*hiLen], sa, sb, sub)
	p[2*hiLen] = 0
	if ca != 0 {
		p[2*hiLen] += binAddInPlace(p[hiLen:2*hiLen], sb)
	}
	if cb != 0 {
		p[2*hiLen] += binAddInPlace(p[hiLen:2*hiLen], sa)
	}
	if ca != 0 && cb != 0 {
		p[2*hiLen]++
	}
	binSubInPlacePropagate(p, z0)
	p[2*hiLen] -= binSubInPlace(p[:2*hiLen], z2)
	binAddAtOffset(dst, m, p)
}

func binCmp(a, b []uint64) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func binIncInPlace(dst []uint64) {
	var c uint64 = 1
	for i := 0; c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
}

func binIncInto(buf, q []uint64) []uint64 {
	var c uint64 = 1
	for i := 0; c != 0 && i < len(q); i++ {
		q[i], c = bits.Add64(q[i], 0, c)
	}
	if c != 0 {
		n := len(q)
		buf[n] = c
		return buf[:n+1]
	}
	return q
}

func binAddSplit(dst, a0, a1 []uint64) uint64 {
	m := len(a0)
	hiLen := len(a1)
	dst = dst[:hiLen]
	a1 = a1[:hiLen]
	var c uint64
	for i, v0 := range a0 {
		dst[i], c = bits.Add64(v0, a1[i], c)
	}
	if hiLen > m {
		dst[m], c = bits.Add64(a1[m], 0, c)
	}
	return c
}

func binAddInPlace(dst, src []uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var c uint64
	for i, sv := range src {
		dst[i], c = bits.Add64(dst[i], sv, c)
	}
	return c
}

func binAddInPlaceShort(dst, src []uint64) uint64 {
	d := dst[:len(src)]
	var c uint64
	for i, sv := range src {
		d[i], c = bits.Add64(d[i], sv, c)
	}
	for i := len(src); c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
	return c
}

func binAddAtOffset(dst []uint64, off int, src []uint64) {
	if len(src) == 0 {
		return
	}
	d := dst[off : off+len(src)]
	var c uint64
	for i, sv := range src {
		d[i], c = bits.Add64(d[i], sv, c)
	}
	for i := off + len(src); c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
}

func binAddAtOffsetMod(dst []uint64, off int, src []uint64) {
	limit := min(len(src), len(dst)-off)
	if limit <= 0 {
		return
	}
	d := dst[off : off+limit]
	s := src[:limit]
	var c uint64
	for i, sv := range s {
		d[i], c = bits.Add64(d[i], sv, c)
	}
	for i := off + limit; c != 0 && i < len(dst); i++ {
		dst[i], c = bits.Add64(dst[i], 0, c)
	}
}

func binSubInPlace(dst, src []uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var b uint64
	for i, sv := range src {
		dst[i], b = bits.Sub64(dst[i], sv, b)
	}
	return b
}

func binSubInPlacePropagate(dst, src []uint64) {
	b := binSubInPlace(dst[:len(src)], src)
	for i := len(src); b != 0 && i < len(dst); i++ {
		dst[i], b = bits.Sub64(dst[i], 0, b)
	}
}
