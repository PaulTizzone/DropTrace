// SPDX-License-Identifier: GPL-3.0-or-later

package qr

import (
	"bytes"
	"strings"
	"testing"
)

// The worked example of thonky.com's QR code tutorial: "HELLO WORLD" at
// version 1-M in alphanumeric mode gives these data codewords, and these
// error correction codewords.
func TestReedSolomon(t *testing.T) {
	data := []byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17}
	want := []byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}
	if got := rsRemainder(data, rsDivisor(10)); !bytes.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// golden was read back by a separate decoder (jsQR) when it was made: a
// change to the encoder that alters it must be checked the same way.
func TestGolden(t *testing.T) {
	c, err := Encode([]byte("otpauth://totp/DropTrace:paul@nas?issuer=DropTrace&secret=ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"))
	if err != nil {
		t.Fatal(err)
	}
	got := c.Rows()
	if len(got) != len(golden) {
		t.Fatalf("size %d, want %d", len(got), len(golden))
	}
	for i := range got {
		if got[i] != golden[i] {
			t.Errorf("row %d:\n got %s\nwant %s", i, got[i], golden[i])
		}
	}
}

func TestVersionsAndPatterns(t *testing.T) {
	for n, ver := range map[int]int{1: 1, 14: 1, 15: 2, 106: 6, 107: 7, 213: 10} {
		c, err := Encode(bytes.Repeat([]byte("a"), n))
		if err != nil {
			t.Fatal(n, err)
		}
		if c.Size != 17+4*ver {
			t.Errorf("%d bytes: size %d, want version %d", n, c.Size, ver)
		}
		// The three finder patterns' centres and corners, and the timing.
		for _, p := range [][2]int{{3, 3}, {3, c.Size - 4}, {c.Size - 4, 3}} {
			if !c.Modules[p[0]][p[1]] || !c.Modules[p[0]-3][p[1]-3] || c.Modules[p[0]-2][p[1]-2] {
				t.Errorf("%d bytes: no finder at %v", n, p)
			}
		}
		for i := 8; i < c.Size-8; i++ {
			if c.Modules[6][i] != (i%2 == 0) || c.Modules[i][6] != (i%2 == 0) {
				t.Errorf("%d bytes: timing at %d", n, i)
			}
		}
		if !c.Modules[c.Size-8][8] {
			t.Errorf("%d bytes: no dark module", n)
		}
	}
	if _, err := Encode(bytes.Repeat([]byte("a"), 214)); err != ErrTooLong {
		t.Errorf("214 bytes: %v", err)
	}
	if r := (&Code{Size: 2, Modules: [][]bool{{true, false}, {false, true}}}).Rows(); strings.Join(r, ",") != "10,01" {
		t.Errorf("Rows: %v", r)
	}
}

var golden = []string{
	"11111110111101010000100000011010101111111",
	"10000010101011111100011100101010101000001",
	"10111010000111111010011111101001101011101",
	"10111010111100111010011100001110101011101",
	"10111010010100010111100110010011001011101",
	"10000010011110001011101001001111101000001",
	"11111110101010101010101010101010101111111",
	"00000000110000110110000100110110100000000",
	"10110111011110010101000010000100001001011",
	"00100101010100110001111101001011010111100",
	"10010010100001110010001110000000100001010",
	"01011001010100101000001111100010000110010",
	"11011110100011111100001100110101110001100",
	"11100001010001000110011101101111111001111",
	"10011110000000001010010010011011111010011",
	"00010001001101100011111010001000100101001",
	"00011111111010101111001100010110110010000",
	"00110101110010000111100010000001110101010",
	"00000010101111101100010001110100110110100",
	"00111100110111101001101111100111110101110",
	"00001110000100111011001111110001011111101",
	"00010001101100110111111101001111101010111",
	"00000010001010100000001111001010000110110",
	"01011001110101010000001111100010111010000",
	"01110011101001000100001110111101100101011",
	"00111100010011001111001010111111100101110",
	"00111010001100011101111001100101001001011",
	"10110000101111010000010110001000001111011",
	"10011111011101010010011101011011000111010",
	"00101001111110010001001010101010010100100",
	"10000010110001101000110111011100000010000",
	"00100101001010011110100010000100000101110",
	"01111011110110011011100101101011111111011",
	"00000000101010011000101000011110100011011",
	"11111110111010001100011100101010101011110",
	"10000010101101001011011011110100100010001",
	"10111010001011001010011110010000111111110",
	"10111010111001110011000010011100010110010",
	"10111010110000101111111001100011000100011",
	"10000010010011000010010110011011110011010",
	"11111110111001101110111111000010111101110",
}
