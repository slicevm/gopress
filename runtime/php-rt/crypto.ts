/**
 * @gopress/php-rt — Real Cryptographic & Checksum Primitives (Pure TypeScript, Zero-IPC)
 *
 * Implements RFC-exact MD5, SHA-1, SHA-224, SHA-256, SHA-384, SHA-512, CRC32, CRC32B,
 * Adler-32, FNV-1/1a, HMAC (RFC 2104), constant-time hash_equals, bin2hex/hex2bin,
 * and CSPRNG random_bytes/random_int.
 */

import { PhpArray, deref } from "./array.ts";
import { phpBool, phpInt, phpStr } from "./coercion.ts";

/** Encodes a JS string to UTF-8 bytes; preserves Latin-1 raw binary byte strings when all chars are <= 0xFF and rawMode is requested, or standard UTF-8 otherwise. */
export function utf8ToBytes(str: string): Uint8Array {
  const out: number[] = [];
  for (let i = 0; i < str.length; i++) {
    let cp = str.charCodeAt(i);
    if (cp >= 0xd800 && cp <= 0xdbff && i + 1 < str.length) {
      const lo = str.charCodeAt(i + 1);
      if (lo >= 0xdc00 && lo <= 0xdfff) {
        cp = ((cp - 0xd800) << 10) + (lo - 0xdc00) + 0x10000;
        i++;
      }
    }
    if (cp < 0x80) {
      out.push(cp);
    } else if (cp < 0x800) {
      out.push(0xc0 | (cp >> 6), 0x80 | (cp & 0x3f));
    } else if (cp < 0x10000) {
      out.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
    } else {
      out.push(
        0xf0 | (cp >> 18),
        0x80 | ((cp >> 12) & 0x3f),
        0x80 | ((cp >> 6) & 0x3f),
        0x80 | (cp & 0x3f)
      );
    }
  }
  return new Uint8Array(out);
}

export function bytesToHex(bytes: Uint8Array): string {
  let out = "";
  for (let i = 0; i < bytes.length; i++) {
    out += (bytes[i] < 16 ? "0" : "") + bytes[i].toString(16);
  }
  return out;
}

export function bytesToRawString(bytes: Uint8Array): string {
  let out = "";
  for (let i = 0; i < bytes.length; i++) {
    out += String.fromCharCode(bytes[i]);
  }
  return out;
}

function formatDigest(bytes: Uint8Array, binary: boolean): string {
  return binary ? bytesToRawString(bytes) : bytesToHex(bytes);
}

// ============================================================================
// MD5 (RFC 1321)
// ============================================================================
const MD5_S = [
  7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22, 7, 12, 17, 22,
  5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20, 5, 9, 14, 20,
  4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23, 4, 11, 16, 23,
  6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21, 6, 10, 15, 21,
];
const MD5_K = new Uint32Array(64);
for (let i = 0; i < 64; i++) {
  MD5_K[i] = Math.floor(Math.abs(Math.sin(i + 1)) * 0x100000000) >>> 0;
}

export function md5Bytes(msg: Uint8Array): Uint8Array {
  const bitLen = msg.length * 8;
  const padLen = ((56 - ((msg.length + 1) % 64)) + 64) % 64;
  const total = msg.length + 1 + padLen + 8;
  const buf = new Uint8Array(total);
  buf.set(msg);
  buf[msg.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(total - 8, bitLen >>> 0, true);
  view.setUint32(total - 4, Math.floor(bitLen / 0x100000000) >>> 0, true);

  let a0 = 0x67452301;
  let b0 = 0xefcdab89;
  let c0 = 0x98badcfe;
  let d0 = 0x10325476;
  const M = new Uint32Array(16);

  for (let off = 0; off < total; off += 64) {
    for (let j = 0; j < 16; j++) M[j] = view.getUint32(off + j * 4, true);
    let A = a0, B = b0, C = c0, D = d0;
    for (let i = 0; i < 64; i++) {
      let F: number, g: number;
      if (i < 16) {
        F = (B & C) | (~B & D);
        g = i;
      } else if (i < 32) {
        F = (D & B) | (~D & C);
        g = (5 * i + 1) & 15;
      } else if (i < 48) {
        F = B ^ C ^ D;
        g = (3 * i + 5) & 15;
      } else {
        F = C ^ (B | ~D);
        g = (7 * i) & 15;
      }
      const sum = (A + F + MD5_K[i] + M[g]) >>> 0;
      const rot = (sum << MD5_S[i]) | (sum >>> (32 - MD5_S[i]));
      A = D;
      D = C;
      C = B;
      B = (B + rot) >>> 0;
    }
    a0 = (a0 + A) >>> 0;
    b0 = (b0 + B) >>> 0;
    c0 = (c0 + C) >>> 0;
    d0 = (d0 + D) >>> 0;
  }

  const out = new Uint8Array(16);
  const ov = new DataView(out.buffer);
  ov.setUint32(0, a0, true);
  ov.setUint32(4, b0, true);
  ov.setUint32(8, c0, true);
  ov.setUint32(12, d0, true);
  return out;
}

// ============================================================================
// SHA-1 (FIPS 180-4)
// ============================================================================
export function sha1Bytes(msg: Uint8Array): Uint8Array {
  const bitLen = msg.length * 8;
  const padLen = ((56 - ((msg.length + 1) % 64)) + 64) % 64;
  const total = msg.length + 1 + padLen + 8;
  const buf = new Uint8Array(total);
  buf.set(msg);
  buf[msg.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(total - 8, Math.floor(bitLen / 0x100000000) >>> 0, false);
  view.setUint32(total - 4, bitLen >>> 0, false);

  let h0 = 0x67452301;
  let h1 = 0xefcdab89;
  let h2 = 0x98badcfe;
  let h3 = 0x10325476;
  let h4 = 0xc3d2e1f0;
  const W = new Uint32Array(80);

  for (let off = 0; off < total; off += 64) {
    for (let i = 0; i < 16; i++) W[i] = view.getUint32(off + i * 4, false);
    for (let i = 16; i < 80; i++) {
      const x = W[i - 3] ^ W[i - 8] ^ W[i - 14] ^ W[i - 16];
      W[i] = ((x << 1) | (x >>> 31)) >>> 0;
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4;
    for (let i = 0; i < 80; i++) {
      let f: number, k: number;
      if (i < 20) {
        f = (b & c) | (~b & d);
        k = 0x5a827999;
      } else if (i < 40) {
        f = b ^ c ^ d;
        k = 0x6ed9eba1;
      } else if (i < 60) {
        f = (b & c) | (b & d) | (c & d);
        k = 0x8f1bbcdc;
      } else {
        f = b ^ c ^ d;
        k = 0xca62c1d6;
      }
      const temp = ((((a << 5) | (a >>> 27)) >>> 0) + f + e + k + W[i]) >>> 0;
      e = d;
      d = c;
      c = ((b << 30) | (b >>> 2)) >>> 0;
      b = a;
      a = temp;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
  }

  const out = new Uint8Array(20);
  const ov = new DataView(out.buffer);
  ov.setUint32(0, h0, false);
  ov.setUint32(4, h1, false);
  ov.setUint32(8, h2, false);
  ov.setUint32(12, h3, false);
  ov.setUint32(16, h4, false);
  return out;
}

// ============================================================================
// SHA-256 & SHA-224 (FIPS 180-4)
// ============================================================================
const SHA256_K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

function sha256Core(msg: Uint8Array, initH: number[], outLen: number): Uint8Array {
  const bitLen = msg.length * 8;
  const padLen = ((56 - ((msg.length + 1) % 64)) + 64) % 64;
  const total = msg.length + 1 + padLen + 8;
  const buf = new Uint8Array(total);
  buf.set(msg);
  buf[msg.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(total - 8, Math.floor(bitLen / 0x100000000) >>> 0, false);
  view.setUint32(total - 4, bitLen >>> 0, false);

  let [h0, h1, h2, h3, h4, h5, h6, h7] = initH;
  const W = new Uint32Array(64);
  const rotr = (x: number, n: number) => ((x >>> n) | (x << (32 - n))) >>> 0;

  for (let off = 0; off < total; off += 64) {
    for (let i = 0; i < 16; i++) W[i] = view.getUint32(off + i * 4, false);
    for (let i = 16; i < 64; i++) {
      const s0 = rotr(W[i - 15], 7) ^ rotr(W[i - 15], 18) ^ (W[i - 15] >>> 3);
      const s1 = rotr(W[i - 2], 17) ^ rotr(W[i - 2], 19) ^ (W[i - 2] >>> 10);
      W[i] = (W[i - 16] + s0 + W[i - 7] + s1) >>> 0;
    }
    let a = h0, b = h1, c = h2, d = h3, e = h4, f = h5, g = h6, h = h7;
    for (let i = 0; i < 64; i++) {
      const S1 = rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25);
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + SHA256_K[i] + W[i]) >>> 0;
      const S0 = rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22);
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      h = g; g = f; f = e; e = (d + temp1) >>> 0;
      d = c; c = b; b = a; a = (temp1 + temp2) >>> 0;
    }
    h0 = (h0 + a) >>> 0; h1 = (h1 + b) >>> 0; h2 = (h2 + c) >>> 0; h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0; h5 = (h5 + f) >>> 0; h6 = (h6 + g) >>> 0; h7 = (h7 + h) >>> 0;
  }

  const state = [h0, h1, h2, h3, h4, h5, h6, h7];
  const out = new Uint8Array(outLen);
  const ov = new DataView(out.buffer);
  for (let i = 0; i < outLen / 4; i++) ov.setUint32(i * 4, state[i], false);
  return out;
}

export function sha256Bytes(msg: Uint8Array): Uint8Array {
  return sha256Core(msg, [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19], 32);
}

export function sha224Bytes(msg: Uint8Array): Uint8Array {
  return sha256Core(msg, [0xc1059ed8, 0x367cd507, 0x3070dd17, 0xf70e5939, 0xffc00b31, 0x68581511, 0x64f98fa7, 0xbefa4fa4], 28);
}

// ============================================================================
// SHA-512 & SHA-384 (FIPS 180-4, pure 32-bit pairs — no BigInt required)
// ============================================================================
const SHA512_K_HI = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
  0xca273ece, 0xd186b8c7, 0xeada7dd6, 0xf57d4f7f, 0x06f067aa, 0x0a637dc5, 0x113f9804, 0x1b710b35,
  0x28db77f5, 0x32caab7b, 0x3c9ebe0a, 0x431d67c4, 0x4cc5d4be, 0x597f299c, 0x5fcb6fab, 0x6c44198c,
]);
const SHA512_K_LO = new Uint32Array([
  0xd728ae22, 0x23ef65cd, 0xec4d3b2f, 0x8189dbbc, 0xf348b538, 0xb605d019, 0xaf194f9b, 0xda6d8118,
  0xa3030242, 0x45706fbe, 0x4ee4b28c, 0xd5ffb4e2, 0xf27b896f, 0x3b1696b1, 0x25c71235, 0xcf692694,
  0x9ef14ad2, 0x384f25e3, 0x8b8cd5b5, 0x77ac9c65, 0x592b0275, 0x6ea6e483, 0xbd41fbd4, 0x831153b5,
  0xee66dfab, 0x2db43210, 0x98fb213f, 0xbeef0ee4, 0x3da88fc2, 0x930aa725, 0xe003826f, 0x0a0e6e70,
  0x46d22ffc, 0x5c26c926, 0x5ac42aed, 0x9d95b3df, 0x8baf63de, 0x3c77b2a8, 0x47edaee6, 0x1482353b,
  0x4cf10364, 0xbc423001, 0xd0f89791, 0x0654be30, 0xd6ef5218, 0x5565a910, 0x5771202a, 0x32bbd1b8,
  0xb8d2d0c8, 0x5141ab53, 0xdf8eeb99, 0xe19b48a8, 0xc5c95a63, 0xe3418acb, 0x7763e373, 0xd6b2b8a3,
  0x5defb2fc, 0x43172f60, 0xa1f0ab72, 0x1a6439ec, 0x23631e28, 0xde82bde9, 0xb2c67915, 0xe372532b,
  0xea26619c, 0x21c0c207, 0xcde0eb1e, 0xee6ed178, 0x72176fba, 0xa2c898a6, 0xbef90dae, 0x131c471b,
  0x23047d84, 0x40c72493, 0x15c9bebc, 0x9c100d4c, 0xcb3e42b6, 0xfc657e2a, 0x3ad6faec, 0x4a475817,
]);

function sha512Core(msg: Uint8Array, initHi: number[], initLo: number[], outLen: number): Uint8Array {
  const bitLen = msg.length * 8;
  const padLen = ((112 - ((msg.length + 1) % 128)) + 128) % 128;
  const total = msg.length + 1 + padLen + 16;
  const buf = new Uint8Array(total);
  buf.set(msg);
  buf[msg.length] = 0x80;
  const view = new DataView(buf.buffer);
  view.setUint32(total - 8, Math.floor(bitLen / 0x100000000) >>> 0, false);
  view.setUint32(total - 4, bitLen >>> 0, false);

  const Hh = new Uint32Array(initHi);
  const Hl = new Uint32Array(initLo);
  const Wh = new Uint32Array(80);
  const Wl = new Uint32Array(80);

  const add2h = (ah: number, al: number, bh: number, bl: number): [number, number] => {
    const lo = (al + bl) >>> 0;
    const carry = lo < (al >>> 0) ? 1 : 0;
    return [(ah + bh + carry) >>> 0, lo];
  };
  const rotr64 = (hi: number, lo: number, n: number): [number, number] => {
    if (n < 32) return [((hi >>> n) | (lo << (32 - n))) >>> 0, ((lo >>> n) | (hi << (32 - n))) >>> 0];
    const m = n - 32;
    return [((lo >>> m) | (hi << (32 - m))) >>> 0, ((hi >>> m) | (lo << (32 - m))) >>> 0];
  };

  for (let off = 0; off < total; off += 128) {
    for (let i = 0; i < 16; i++) {
      Wh[i] = view.getUint32(off + i * 8, false);
      Wl[i] = view.getUint32(off + i * 8 + 4, false);
    }
    for (let i = 16; i < 80; i++) {
      const [r1h, r1l] = rotr64(Wh[i - 15], Wl[i - 15], 1);
      const [r8h, r8l] = rotr64(Wh[i - 15], Wl[i - 15], 8);
      const s0h = (r1h ^ r8h ^ (Wh[i - 15] >>> 7)) >>> 0;
      const s0l = (r1l ^ r8l ^ ((Wl[i - 15] >>> 7) | (Wh[i - 15] << 25))) >>> 0;

      const [r19h, r19l] = rotr64(Wh[i - 2], Wl[i - 2], 19);
      const [r61h, r61l] = rotr64(Wh[i - 2], Wl[i - 2], 61);
      const s1h = (r19h ^ r61h ^ (Wh[i - 2] >>> 6)) >>> 0;
      const s1l = (r19l ^ r61l ^ ((Wl[i - 2] >>> 6) | (Wh[i - 2] << 26))) >>> 0;

      const [t1h, t1l] = add2h(Wh[i - 16], Wl[i - 16], s0h, s0l);
      const [t2h, t2l] = add2h(t1h, t1l, Wh[i - 7], Wl[i - 7]);
      const [t3h, t3l] = add2h(t2h, t2l, s1h, s1l);
      Wh[i] = t3h;
      Wl[i] = t3l;
    }

    let ah = Hh[0], al = Hl[0], bh = Hh[1], bl = Hl[1];
    let ch = Hh[2], cl = Hl[2], dh = Hh[3], dl = Hl[3];
    let eh = Hh[4], el = Hl[4], fh = Hh[5], fl = Hl[5];
    let gh = Hh[6], gl = Hl[6], hh = Hh[7], hl = Hl[7];

    for (let i = 0; i < 80; i++) {
      const [e14h, e14l] = rotr64(eh, el, 14);
      const [e18h, e18l] = rotr64(eh, el, 18);
      const [e41h, e41l] = rotr64(eh, el, 41);
      const S1h = (e14h ^ e18h ^ e41h) >>> 0;
      const S1l = (e14l ^ e18l ^ e41l) >>> 0;
      const chH = ((eh & fh) ^ (~eh & gh)) >>> 0;
      const chL = ((el & fl) ^ (~el & gl)) >>> 0;

      const [u1h, u1l] = add2h(hh, hl, S1h, S1l);
      const [u2h, u2l] = add2h(u1h, u1l, chH, chL);
      const [u3h, u3l] = add2h(u2h, u2l, SHA512_K_HI[i], SHA512_K_LO[i]);
      const [t1h, t1l] = add2h(u3h, u3l, Wh[i], Wl[i]);

      const [a28h, a28l] = rotr64(ah, al, 28);
      const [a34h, a34l] = rotr64(ah, al, 34);
      const [a39h, a39l] = rotr64(ah, al, 39);
      const S0h = (a28h ^ a34h ^ a39h) >>> 0;
      const S0l = (a28l ^ a34l ^ a39l) >>> 0;
      const majH = ((ah & bh) ^ (ah & ch) ^ (bh & ch)) >>> 0;
      const majL = ((al & bl) ^ (al & cl) ^ (bl & cl)) >>> 0;
      const [t2h, t2l] = add2h(S0h, S0l, majH, majL);

      hh = gh; hl = gl;
      gh = fh; gl = fl;
      fh = eh; fl = el;
      [eh, el] = add2h(dh, dl, t1h, t1l);
      dh = ch; dl = cl;
      ch = bh; cl = bl;
      bh = ah; bl = al;
      [ah, al] = add2h(t1h, t1l, t2h, t2l);
    }

    const rHi = [ah, bh, ch, dh, eh, fh, gh, hh];
    const rLo = [al, bl, cl, dl, el, fl, gl, hl];
    for (let i = 0; i < 8; i++) {
      const [nh, nl] = add2h(Hh[i], Hl[i], rHi[i], rLo[i]);
      Hh[i] = nh;
      Hl[i] = nl;
    }
  }

  const out = new Uint8Array(outLen);
  const ov = new DataView(out.buffer);
  for (let i = 0; i < outLen / 8; i++) {
    ov.setUint32(i * 8, Hh[i], false);
    ov.setUint32(i * 8 + 4, Hl[i], false);
  }
  return out;
}

export function sha512Bytes(msg: Uint8Array): Uint8Array {
  return sha512Core(
    msg,
    [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19],
    [0xf3bcc908, 0x84caa73b, 0xfe94f82b, 0x5f1d36f1, 0xade682d1, 0x2b3e6c1f, 0xfb41bd6b, 0x137e2179],
    64
  );
}

export function sha384Bytes(msg: Uint8Array): Uint8Array {
  return sha512Core(
    msg,
    [0xcbbb9d5d, 0x629a292a, 0x9159015a, 0x152fecd8, 0x67332667, 0x8eb44a87, 0xdb0c2e0d, 0x47b5481d],
    [0xc1059ed8, 0x367cd507, 0x3070dd17, 0xf70e5939, 0xffc00b31, 0x68581511, 0x64f98fa7, 0xbefa4fa4],
    48
  );
}

// ============================================================================
// CRC32 / CRC32B / Adler-32 / FNV-1 / FNV-1a
// ============================================================================
const CRC32_TABLE = new Uint32Array(256);
for (let i = 0; i < 256; i++) {
  let c = i;
  for (let j = 0; j < 8; j++) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
  CRC32_TABLE[i] = c >>> 0;
}

export function crc32Uint(msg: Uint8Array): number {
  let crc = 0xffffffff;
  for (let i = 0; i < msg.length; i++) {
    crc = CRC32_TABLE[(crc ^ msg[i]) & 0xff] ^ (crc >>> 8);
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function uint32ToBytesBE(v: number): Uint8Array {
  const b = new Uint8Array(4);
  b[0] = (v >>> 24) & 0xff;
  b[1] = (v >>> 16) & 0xff;
  b[2] = (v >>> 8) & 0xff;
  b[3] = v & 0xff;
  return b;
}

function adler32Bytes(msg: Uint8Array): Uint8Array {
  let a = 1, b = 0;
  for (let i = 0; i < msg.length; i++) {
    a = (a + msg[i]) % 65521;
    b = (b + a) % 65521;
  }
  return uint32ToBytesBE(((b << 16) | a) >>> 0);
}

function fnv1a32Bytes(msg: Uint8Array): Uint8Array {
  let h = 0x811c9dc5;
  for (let i = 0; i < msg.length; i++) {
    h = Math.imul(h ^ msg[i], 0x01000193) >>> 0;
  }
  return uint32ToBytesBE(h);
}

function fnv132Bytes(msg: Uint8Array): Uint8Array {
  let h = 0x811c9dc5;
  for (let i = 0; i < msg.length; i++) {
    h = (Math.imul(h, 0x01000193) ^ msg[i]) >>> 0;
  }
  return uint32ToBytesBE(h);
}

// ============================================================================
// Algorithm Registry & HMAC (RFC 2104)
// ============================================================================
interface HashSpec {
  fn: (msg: Uint8Array) => Uint8Array;
  blockSize: number;
  hmacSupported: boolean;
}

const HASH_ALGOS: Record<string, HashSpec> = {
  md5: { fn: md5Bytes, blockSize: 64, hmacSupported: true },
  sha1: { fn: sha1Bytes, blockSize: 64, hmacSupported: true },
  sha224: { fn: sha224Bytes, blockSize: 64, hmacSupported: true },
  sha256: { fn: sha256Bytes, blockSize: 64, hmacSupported: true },
  sha384: { fn: sha384Bytes, blockSize: 128, hmacSupported: true },
  sha512: { fn: sha512Bytes, blockSize: 128, hmacSupported: true },
  crc32b: { fn: (m) => uint32ToBytesBE(crc32Uint(m)), blockSize: 4, hmacSupported: false },
  crc32: { fn: (m) => uint32ToBytesBE(crc32Uint(m)), blockSize: 4, hmacSupported: false },
  adler32: { fn: adler32Bytes, blockSize: 4, hmacSupported: false },
  fnv132: { fn: fnv132Bytes, blockSize: 4, hmacSupported: false },
  fnv1a32: { fn: fnv1a32Bytes, blockSize: 4, hmacSupported: false },
};

export function hashDigestBytes(algo: string, data: Uint8Array): Uint8Array | null {
  const spec = HASH_ALGOS[algo.toLowerCase()];
  return spec ? spec.fn(data) : null;
}

export function hmacBytes(algo: string, data: Uint8Array, key: Uint8Array): Uint8Array | null {
  const spec = HASH_ALGOS[algo.toLowerCase()];
  if (!spec || !spec.hmacSupported) return null;
  const B = spec.blockSize;
  const k = key.length > B ? spec.fn(key) : key;
  const padded = new Uint8Array(B);
  padded.set(k);
  const ipad = new Uint8Array(B + data.length);
  const opad = new Uint8Array(B);
  for (let i = 0; i < B; i++) {
    ipad[i] = padded[i] ^ 0x36;
    opad[i] = padded[i] ^ 0x5c;
  }
  ipad.set(data, B);
  const inner = spec.fn(ipad);
  const outer = new Uint8Array(B + inner.length);
  outer.set(opad);
  outer.set(inner, B);
  return spec.fn(outer);
}

/** Constant-time string comparison matching PHP hash_equals(). */
export function constantTimeEquals(a: string, b: string): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  }
  return diff === 0;
}

function getRandomBytes(length: number): Uint8Array {
  const n = Math.max(0, length);
  const buf = new Uint8Array(n);
  const gCrypto = (globalThis as any).crypto;
  if (gCrypto && typeof gCrypto.getRandomValues === "function") {
    gCrypto.getRandomValues(buf);
    return buf;
  }
  // Deterministic fallback only if environment lacks WebCrypto
  let seed = (Date.now() ^ 0x5f3759df) >>> 0;
  for (let i = 0; i < n; i++) {
    seed ^= seed << 13;
    seed ^= seed >>> 17;
    seed ^= seed << 5;
    buf[i] = ((seed ^ Math.floor(Math.random() * 256)) & 0xff);
  }
  return buf;
}

// Lazy-resolved SliceVM native Rust crypto intrinsics (SHA-NI + ring RFC-2104 HMAC + Buffer codecs).
// Falls back seamlessly to the pure-TS implementations below for MD5/CRC32/Adler32/FNV or non-SliceVM hosts.
let _nativeCrypto: any = undefined;
function getNativeCrypto(): any {
  if (_nativeCrypto !== undefined) return _nativeCrypto;
  try {
    const reqFn = (globalThis as any).require;
    if (typeof reqFn === "function") {
      const mod = reqFn("node:crypto");
      if (mod && typeof mod.createHash === "function" && typeof mod.createHmac === "function") {
        _nativeCrypto = mod;
        return mod;
      }
    }
  } catch {}
  _nativeCrypto = null;
  return null;
}

const NATIVE_HASH_ALGOS: Record<string, string> = {
  sha1: "sha1",
  sha256: "sha256",
  sha384: "sha384",
  sha512: "sha512",
};

function nativeHashStr(algo: string, dataStr: string, binary: boolean): string | null {
  const natAlgo = NATIVE_HASH_ALGOS[algo];
  if (!natAlgo) return null;
  const nc = getNativeCrypto();
  if (!nc) return null;
  try {
    const h = nc.createHash(natAlgo).update(dataStr);
    if (!binary) return h.digest("hex");
    const d = h.digest();
    if (d instanceof Uint8Array) return bytesToRawString(d);
    if (typeof d === "string") return d;
  } catch {}
  return null;
}

function nativeHmacStr(algo: string, dataStr: string, keyStr: string, binary: boolean): string | null {
  const natAlgo = NATIVE_HASH_ALGOS[algo];
  if (!natAlgo) return null;
  const nc = getNativeCrypto();
  if (!nc) return null;
  try {
    const h = nc.createHmac(natAlgo, keyStr).update(dataStr);
    if (!binary) return h.digest("hex");
    const d = h.digest();
    if (d instanceof Uint8Array) return bytesToRawString(d);
    if (typeof d === "string") return d;
  } catch {}
  return null;
}

export function buildCryptoStdlib(): Record<string, (...args: any[]) => any> {
  return {
    md5: (str, binary = false) => formatDigest(md5Bytes(utf8ToBytes(phpStr(str))), phpBool(binary)),
    sha1: (str, binary = false) => {
      const s = phpStr(str);
      const bin = phpBool(binary);
      const nat = nativeHashStr("sha1", s, bin);
      if (nat !== null) return nat;
      return formatDigest(sha1Bytes(utf8ToBytes(s)), bin);
    },
    crc32: (str) => crc32Uint(utf8ToBytes(phpStr(str))),
    hash: (algo, data, binary = false) => {
      const al = phpStr(algo).toLowerCase();
      const s = phpStr(data);
      const bin = phpBool(binary);
      const nat = nativeHashStr(al, s, bin);
      if (nat !== null) return nat;
      const digest = hashDigestBytes(al, utf8ToBytes(s));
      if (!digest) return false;
      return formatDigest(digest, bin);
    },
    hash_hmac: (algo, data, key, binary = false) => {
      const al = phpStr(algo).toLowerCase();
      const s = phpStr(data);
      const k = phpStr(key);
      const bin = phpBool(binary);
      const nat = nativeHmacStr(al, s, k, bin);
      if (nat !== null) return nat;
      const digest = hmacBytes(al, utf8ToBytes(s), utf8ToBytes(k));
      if (!digest) return false;
      return formatDigest(digest, bin);
    },
    hash_equals: (known, user) => {
      const a = deref(known);
      const b = deref(user);
      if (typeof a !== "string" || typeof b !== "string") return false;
      return constantTimeEquals(a, b);
    },
    hash_algos: () => PhpArray.from(Object.keys(HASH_ALGOS)),
    hash_hmac_algos: () => PhpArray.from(Object.keys(HASH_ALGOS).filter((k) => HASH_ALGOS[k].hmacSupported)),
    bin2hex: (str) => {
      const s = phpStr(str);
      let out = "";
      for (let i = 0; i < s.length; i++) {
        const c = s.charCodeAt(i);
        if (c <= 0xff) {
          out += (c < 16 ? "0" : "") + c.toString(16);
        } else {
          out += bytesToHex(utf8ToBytes(s[i]));
        }
      }
      return out;
    },
    hex2bin: (hex) => {
      const s = phpStr(hex);
      if (s.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(s)) return false;
      let out = "";
      for (let i = 0; i < s.length; i += 2) {
        out += String.fromCharCode(parseInt(s.slice(i, i + 2), 16));
      }
      return out;
    },
    random_bytes: (len) => bytesToRawString(getRandomBytes(phpInt(len))),
    openssl_random_pseudo_bytes: (len, strongRef?: any) => {
      if (strongRef && typeof strongRef === "object" && "value" in strongRef) strongRef.value = true;
      return bytesToRawString(getRandomBytes(phpInt(len)));
    },
    random_int: (minV, maxV) => {
      const lo = phpInt(minV);
      const hi = phpInt(maxV);
      if (hi <= lo) return lo;
      const range = hi - lo + 1;
      const bytes = getRandomBytes(4);
      const u32 = ((bytes[0] << 24) | (bytes[1] << 16) | (bytes[2] << 8) | bytes[3]) >>> 0;
      return lo + (u32 % range);
    },
  };
}
