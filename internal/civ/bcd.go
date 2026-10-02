package civ

import (
	"math/big"
)

// FreqDigitsIC910 is the BCD digit count for IC-910 frequency data (5 bytes).
const FreqDigitsIC910 = 10

// ToBCD encodes freqHz as little-endian packed BCD nibbles: each output byte
// holds two decimal digits with the low nibble = units and high nibble = tens,
// least-significant pair first (Hamlib to_bcd). The value is zero-padded to
// `digits` decimal digits (must be even).
// Example: 145000000 Hz, 10 digits -> 00 00 00 45 01.
func ToBCD(freqHz uint64, digits int) ([]byte, error) {
	if digits < 2 || digits%2 != 0 {
		return nil, ErrBCDRange
	}
	max := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	if new(big.Int).SetUint64(freqHz).Cmp(max) >= 0 {
		return nil, ErrBCDRange
	}
	out := make([]byte, digits/2)
	for i := range out {
		pair := freqHz % 100
		freqHz /= 100
		out[i] = byte(pair%10) | byte(pair/10)<<4
	}
	return out, nil
}

// FromBCD decodes little-endian packed BCD nibbles (inverse of ToBCD).
func FromBCD(b []byte) uint64 {
	var v uint64
	scale := uint64(1)
	for _, c := range b {
		v += uint64(c&0x0F)*scale + uint64(c>>4)*scale*10
		scale *= 100
	}
	return v
}

// EncodeFreq encodes a frequency for the IC-910: 10 BCD digits = 5 bytes.
func EncodeFreq(freqHz uint64) ([]byte, error) {
	return ToBCD(freqHz, FreqDigitsIC910)
}

// ToBCDBE encodes value as big-endian packed BCD nibbles (Hamlib to_bcd_be):
// each byte holds two decimal digits with the high nibble = tens and low nibble
// = units, most-significant pair first. `digits` must be even.
// Example: 885, 6 digits -> 00 08 85 (CTCSS tone in tenths of Hz).
func ToBCDBE(value uint64, digits int) ([]byte, error) {
	if digits < 2 || digits%2 != 0 {
		return nil, ErrBCDRange
	}
	max := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	if new(big.Int).SetUint64(value).Cmp(max) >= 0 {
		return nil, ErrBCDRange
	}
	// Extract decimal digits most-significant first, zero-padded.
	digs := make([]int, digits)
	for i := digits - 1; i >= 0; i-- {
		digs[i] = int(value % 10)
		value /= 10
	}
	out := make([]byte, digits/2)
	for i := range out {
		out[i] = byte(digs[2*i]<<4 | digs[2*i+1])
	}
	return out, nil
}

// FromBCDBE decodes big-endian packed BCD nibbles (inverse of ToBCDBE).
func FromBCDBE(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v*10 + uint64(c>>4)
		v = v*10 + uint64(c&0x0F)
	}
	return v
}

// EncodeLevel encodes a 0..255 control value as the 2-byte big-endian BCD
// field Icom level commands use (Hamlib to_bcd_be(val, 4)): 128 -> 01 28.
func EncodeLevel(v int) ([]byte, error) {
	if v < 0 || v > 9999 {
		return nil, ErrBCDRange
	}
	return ToBCDBE(uint64(v), 4)
}

// DecodeLevel decodes a big-endian BCD level field of any length (Hamlib
// from_bcd_be(buf, len*2)).
func DecodeLevel(b []byte) int { return int(FromBCDBE(b)) }
