#!/usr/bin/env python3
"""Find CryptoNote base58 prefixes whose addresses always start with a chosen letter."""
A = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
SIZES = [0, 2, 3, 5, 6, 7, 9, 10, 11]
def enc_block(b, size):
    n = int.from_bytes(b, "big")
    out = []
    for _ in range(SIZES[len(b)] if False else [0,2,3,5,6,7,9,10,11][len(b)]):
        out.append(A[n % 58]); n //= 58
    return "".join(reversed(out))
def encode(data):
    res = ""
    for i in range(0, len(data), 8):
        res += enc_block(data[i:i+8], 0)
    return res
def first_char(prefix, body_len, fill):
    data = bytes([prefix]) + bytes([fill]) * body_len + bytes([fill]) * 4
    return encode(data)
import sys
for name, body in (("standard", 64), ("integrated", 72), ("subaddress", 64)):
    print(name)
    for p in range(1, 128):
        lo, hi = first_char(p, body, 0x00), first_char(p, body, 0xff)
        if lo[0] == hi[0] and lo[:2] == hi[:2] or lo[0] == hi[0]:
            print("  prefix", p, "len", len(lo), "first char", lo[0], hi[0])
