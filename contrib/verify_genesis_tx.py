#!/usr/bin/env python3
"""Recompute TecnoCoin's genesis transaction from a founder address (independent of the C++ tool).

Usage:  python3 verify_genesis_tx.py <T-address>

Prints the spend/view public keys decoded from the address and the exact GENESIS_TX hex that
src/tecnocoin_genesis/main.cpp must produce. Run it after changing the founder keys: its output
must equal the GENESIS_TX constant in src/cryptonote_config.h, which is also what CI checks.
Pure standard library, no dependencies.
"""
import sys

ALPHABET = '123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz'
MASK = (1 << 64) - 1
RC = [0x0000000000000001,0x0000000000008082,0x800000000000808A,0x8000000080008000,
      0x000000000000808B,0x0000000080000001,0x8000000080008081,0x8000000000008009,
      0x000000000000008A,0x0000000000000088,0x0000000080008009,0x000000008000000A,
      0x000000008000808B,0x800000000000008B,0x8000000000008089,0x8000000000008003,
      0x8000000000008002,0x8000000000000080,0x000000000000800A,0x800000008000000A,
      0x8000000080008081,0x8000000000008080,0x0000000080000001,0x8000000080008008]
R = [[0,36,3,41,18],[1,44,10,45,2],[62,6,43,15,61],[28,55,25,21,56],[27,20,39,8,14]]

def rol(x, n):
    n %= 64
    return x if n == 0 else (((x << n) | (x >> (64 - n))) & MASK)

def keccak_f(A):
    for rnd in range(24):
        C = [A[x] ^ A[x+5] ^ A[x+10] ^ A[x+15] ^ A[x+20] for x in range(5)]
        D = [C[(x-1) % 5] ^ rol(C[(x+1) % 5], 1) for x in range(5)]
        for x in range(5):
            for y in range(5):
                A[x+5*y] ^= D[x]
        B = [0]*25
        for x in range(5):
            for y in range(5):
                B[y + 5*((2*x + 3*y) % 5)] = rol(A[x+5*y], R[x][y])
        for x in range(5):
            for y in range(5):
                A[x+5*y] = B[x+5*y] ^ ((~B[(x+1) % 5 + 5*y]) & B[(x+2) % 5 + 5*y])
        A[0] ^= RC[rnd]
    return A

def keccak256(data):
    rate = 136
    pad = rate - (len(data) % rate)
    data = data + b'\x81' if pad == 1 else data + b'\x01' + b'\x00'*(pad-2) + b'\x80'
    A = [0]*25
    for off in range(0, len(data), rate):
        blk = data[off:off+rate]
        for i in range(rate // 8):
            A[i] ^= int.from_bytes(blk[8*i:8*i+8], 'little')
        keccak_f(A)
    return b''.join(A[i].to_bytes(8, 'little') for i in range(4))[:32]

# ---- ed25519 ----
p = 2**255 - 19
q = 2**252 + 27742317777372353535851937790883648493
d = (-121665 * pow(121666, p-2, p)) % p
I = pow(2, (p-1)//4, p)
By = (4 * pow(5, p-2, p)) % p
Bx = 15112221349535400772501151409588531511454012693041857206046113283949847762202
B = (Bx, By, 1, Bx*By % p)
IDENT = (0, 1, 1, 0)

def sqrt_mod(a):
    x = pow(a, (p+3)//8, p)
    if (x*x - a) % p != 0:
        x = (x*I) % p
    if (x*x - a) % p != 0:
        raise ValueError("not a square")
    return x

def padd(P, Q):
    X1, Y1, Z1, T1 = P; X2, Y2, Z2, T2 = Q
    A = ((Y1-X1)*(Y2-X2)) % p; Bb = ((Y1+X1)*(Y2+X2)) % p
    C = (T1*2*d*T2) % p; D = (Z1*2*Z2) % p
    E = (Bb-A) % p; F = (D-C) % p; G = (D+C) % p; H = (Bb+A) % p
    return (E*F % p, G*H % p, F*G % p, E*H % p)

def smul(P, e):
    Rr, Q = IDENT, P
    while e > 0:
        if e & 1:
            Rr = padd(Rr, Q)
        Q = padd(Q, Q); e >>= 1
    return Rr

def enc(P):
    X, Y, Z, T = P
    zi = pow(Z, p-2, p)
    x, y = X*zi % p, Y*zi % p
    b = bytearray(y.to_bytes(32, 'little'))
    b[31] |= (x & 1) << 7
    return bytes(b)

def dec(b):
    y = int.from_bytes(b, 'little'); sign = (y >> 255) & 1; y &= (1 << 255) - 1
    u = (y*y - 1) % p; v = (d*y*y + 1) % p
    x = sqrt_mod(u * pow(v, p-2, p) % p)
    if (x & 1) != sign:
        x = p - x
    return (x, y, 1, x*y % p)

def mul8(P):
    P2 = padd(P, P); P4 = padd(P2, P2)
    return padd(P4, P4)

# ---- monero encoding ----
def sc_reduce32(h):
    return (int.from_bytes(h, 'little') % q).to_bytes(32, 'little')

def hash_to_scalar(data):
    return sc_reduce32(keccak256(data))

def varint(n):
    out = bytearray()
    while True:
        b = n & 0x7f; n >>= 7
        out.append(b | (0x80 if n else 0))
        if not n:
            return bytes(out)

def generate_key_derivation(pub, sec):
    return enc(mul8(smul(dec(pub), int.from_bytes(sec, 'little'))))

def derive_public_key(derivation, index, base):
    s = hash_to_scalar(derivation + varint(index))
    return enc(padd(smul(B, int.from_bytes(s, 'little')), dec(base)))

PREMINE_ATOMIC = 95000000000000000   # 950,000 TEC at 10^-11
UNLOCK_TIME = 60
TX_KEY_SEED = b"TecnoCoin genesis tx key v1"

def build_genesis_tx(spend_pub, view_pub):
    txsec = hash_to_scalar(TX_KEY_SEED)
    txpub = enc(smul(B, int.from_bytes(txsec, 'little')))
    der = generate_key_derivation(view_pub, txsec)
    outkey = derive_public_key(der, 0, spend_pub)
    extra = b'\x01' + txpub
    tx = bytearray()
    tx += varint(2)                       # version
    tx += varint(UNLOCK_TIME)             # unlock_time
    tx += varint(1) + b'\xff' + varint(0)  # one vin: txin_gen, height 0
    tx += varint(1)                       # one vout
    tx += varint(PREMINE_ATOMIC) + varint(2) + outkey   # amount, txout_to_key, key
    tx += varint(len(extra)) + extra      # extra (length prefixed)
    tx += varint(0)                       # rct signature type Null
    return tx.hex(), txpub.hex(), outkey.hex()

# ---- base58 address ----
DEC = {2:1, 3:2, 5:3, 6:4, 7:5, 9:6, 10:7}
ENC = {1:2, 2:3, 3:5, 4:6, 5:7, 6:9, 7:10}

def b58_decode_block(s):
    v = 0
    for ch in s:
        v = v*58 + ALPHABET.index(ch)
    return v.to_bytes(8 if len(s) == 11 else DEC[len(s)], 'big')

def b58_encode_block(b):
    v = int.from_bytes(b, 'big'); out = []
    for _ in range(11 if len(b) == 8 else ENC[len(b)]):
        out.append(ALPHABET[v % 58]); v //= 58
    return ''.join(reversed(out))

def b58_decode(s):
    out, i = b'', 0
    while len(s) - i >= 11:
        out += b58_decode_block(s[i:i+11]); i += 11
    if i < len(s):
        out += b58_decode_block(s[i:])
    return out

def b58_encode(raw):
    out, i = '', 0
    while len(raw) - i >= 8:
        out += b58_encode_block(raw[i:i+8]); i += 8
    if i < len(raw):
        out += b58_encode_block(raw[i:])
    return out

def read_varint(b, i=0):
    v = s = 0
    while True:
        c = b[i]; i += 1
        v |= (c & 0x7f) << s; s += 7
        if not c & 0x80:
            return v, i

def write_varint(v):
    out = b''
    while True:
        c = v & 0x7f; v >>= 7
        out += bytes([c | (0x80 if v else 0)])
        if not v:
            return out

def decode_address(addr):
    raw = b58_decode(addr)
    prefix, i = read_varint(raw, 0)
    spend, view = raw[i:i+32], raw[i+32:i+64]
    csum = raw[i+64:i+68]
    body = raw[:i+64]
    if csum != keccak256(body)[:4]:
        raise ValueError("address checksum does not match")
    if b58_encode(body + csum) != addr:
        raise ValueError("address does not re-encode")
    return prefix, spend, view

def main():
    if len(sys.argv) != 2:
        print(__doc__)
        return 2
    addr = sys.argv[1].strip()
    prefix, spend, view = decode_address(addr)
    print("address          :", addr, f"({len(addr)} chars)")
    print("prefix           :", prefix)
    print("checksum         : OK, re-encodes to the same address")
    print("spend public key :", spend.hex())
    print("view public key  :", view.hex())
    tx, txpub, outkey = build_genesis_tx(spend, view)
    print("genesis tx pubkey:", txpub)
    print("genesis out key  :", outkey)
    print("GENESIS_TX       :", tx)
    print("bytes            :", len(tx)//2)
    return 0

if __name__ == '__main__':
    sys.exit(main())
