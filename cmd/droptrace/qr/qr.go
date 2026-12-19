// SPDX-License-Identifier: GPL-3.0-or-later

// Package qr makes QR codes (ISO/IEC 18004), for the web page to show the
// authenticator app's setup link (#109). Only what that needs: byte mode,
// error correction level M (15% of the code can be lost), versions 1 to 10
// (up to 213 bytes). The standard library has no QR encoder.
package qr

import (
	"errors"
)

// ecBlocks is one version's error correction at level M: the error
// correction codewords per block, and the blocks of each length.
type ecBlocks struct {
	ecPer          int
	n1, data1      int // blocks in the first group, data codewords in each
	n2, data2      int // the second group (one codeword longer), if any
	alignPositions []int
}

// levelM is ISO/IEC 18004's table 9 (level M) and annex E's alignment
// pattern centres, versions 1 to 10.
var levelM = []ecBlocks{
	{}, // no version 0
	{10, 1, 16, 0, 0, nil},
	{16, 1, 28, 0, 0, []int{6, 18}},
	{26, 1, 44, 0, 0, []int{6, 22}},
	{18, 2, 32, 0, 0, []int{6, 26}},
	{24, 2, 43, 0, 0, []int{6, 30}},
	{16, 4, 27, 0, 0, []int{6, 34}},
	{18, 4, 31, 0, 0, []int{6, 22, 38}},
	{22, 2, 38, 2, 39, []int{6, 24, 42}},
	{22, 3, 36, 2, 37, []int{6, 26, 46}},
	{26, 4, 43, 1, 44, []int{6, 28, 50}},
}

func (e ecBlocks) dataCodewords() int { return e.n1*e.data1 + e.n2*e.data2 }

// Code is a QR code's modules: Modules[row][col], true for dark. It has no
// quiet zone: leave four modules' space around it.
type Code struct {
	Size    int
	Modules [][]bool
}

// ErrTooLong is returned for more than 213 bytes.
var ErrTooLong = errors.New("too long for a QR code here (at most 213 bytes)")

// Encode makes the smallest QR code that holds data.
func Encode(data []byte) (*Code, error) {
	ver := 0
	for v := 1; v < len(levelM); v++ {
		countBits := 8
		if v >= 10 {
			countBits = 16
		}
		if 4+countBits+8*len(data) <= 8*levelM[v].dataCodewords() {
			ver = v
			break
		}
	}
	if ver == 0 {
		return nil, ErrTooLong
	}
	q := newSymbol(ver)
	q.drawFunctionPatterns()
	q.drawCodewords(q.addECAndInterleave(q.dataBits(data)))
	best, bestScore := 0, -1
	for m := 0; m < 8; m++ {
		q.applyMask(m)
		q.drawFormatBits(m)
		if s := q.penalty(); bestScore < 0 || s < bestScore {
			best, bestScore = m, s
		}
		q.applyMask(m) // undo
	}
	q.applyMask(best)
	q.drawFormatBits(best)
	return &Code{Size: q.size, Modules: q.mod}, nil
}

type symbol struct {
	ver  int
	size int
	mod  [][]bool
	fn   [][]bool // a function pattern, not data
}

func newSymbol(ver int) *symbol {
	s := &symbol{ver: ver, size: 17 + 4*ver}
	s.mod = make([][]bool, s.size)
	s.fn = make([][]bool, s.size)
	for i := range s.mod {
		s.mod[i] = make([]bool, s.size)
		s.fn[i] = make([]bool, s.size)
	}
	return s
}

func (s *symbol) set(row, col int, dark bool) {
	s.mod[row][col] = dark
	s.fn[row][col] = true
}

func (s *symbol) drawFunctionPatterns() {
	for i := 0; i < s.size; i++ { // timing patterns
		s.set(6, i, i%2 == 0)
		s.set(i, 6, i%2 == 0)
	}
	s.drawFinder(3, 3)
	s.drawFinder(3, s.size-4)
	s.drawFinder(s.size-4, 3)
	pos := levelM[s.ver].alignPositions
	last := len(pos) - 1
	for i, r := range pos {
		for j, c := range pos {
			if i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0 {
				continue // the finders are there
			}
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					s.set(r+dr, c+dc, max(abs(dr), abs(dc)) != 1)
				}
			}
		}
	}
	s.drawFormatBits(0) // reserves the format areas; drawn again with the mask
	if s.ver >= 7 {
		rem := s.ver
		for i := 0; i < 12; i++ {
			rem = rem<<1 ^ (rem>>11)*0x1f25
		}
		bits := s.ver<<12 | rem
		for i := 0; i < 18; i++ {
			dark := bits>>i&1 == 1
			a, b := s.size-11+i%3, i/3
			s.set(b, a, dark)
			s.set(a, b, dark)
		}
	}
}

// drawFinder draws a finder pattern centred on (row, col), with its light
// separator.
func (s *symbol) drawFinder(row, col int) {
	for dr := -4; dr <= 4; dr++ {
		for dc := -4; dc <= 4; dc++ {
			r, c := row+dr, col+dc
			if r < 0 || r >= s.size || c < 0 || c >= s.size {
				continue
			}
			d := max(abs(dr), abs(dc))
			s.set(r, c, d != 2 && d != 4)
		}
	}
}

// drawFormatBits draws both copies of the format information: level M (00)
// and the mask, with their BCH code.
func (s *symbol) drawFormatBits(mask int) {
	data := 0<<3 | mask // level M's bits are 00
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 == 1 }
	for i := 0; i <= 5; i++ {
		s.set(i, 8, bit(i))
	}
	s.set(7, 8, bit(6))
	s.set(8, 8, bit(7))
	s.set(8, 7, bit(8))
	for i := 9; i < 15; i++ {
		s.set(8, 14-i, bit(i))
	}
	for i := 0; i < 8; i++ {
		s.set(8, s.size-1-i, bit(i))
	}
	for i := 8; i < 15; i++ {
		s.set(s.size-15+i, 8, bit(i))
	}
	s.set(s.size-8, 8, true) // the dark module
}

// dataBits is the data codewords: byte mode, the count, the bytes, the
// terminator and the padding.
func (s *symbol) dataBits(data []byte) []byte {
	var bits []bool
	put := func(v, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, v>>i&1 == 1)
		}
	}
	put(0b0100, 4)
	if s.ver >= 10 {
		put(len(data), 16)
	} else {
		put(len(data), 8)
	}
	for _, b := range data {
		put(int(b), 8)
	}
	capBits := 8 * levelM[s.ver].dataCodewords()
	put(0, min(4, capBits-len(bits)))
	for len(bits)%8 != 0 {
		bits = append(bits, false)
	}
	out := make([]byte, 0, capBits/8)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			if bits[i+j] {
				b |= 1 << (7 - j)
			}
		}
		out = append(out, b)
	}
	for pad := byte(0xec); len(out) < capBits/8; pad ^= 0xec ^ 0x11 {
		out = append(out, pad)
	}
	return out
}

// addECAndInterleave splits the data into blocks, adds each block's
// Reed-Solomon codewords, and interleaves them as the symbol holds them.
func (s *symbol) addECAndInterleave(data []byte) []byte {
	e := levelM[s.ver]
	div := rsDivisor(e.ecPer)
	var blocks, ecs [][]byte
	k := 0
	for i := 0; i < e.n1+e.n2; i++ {
		n := e.data1
		if i >= e.n1 {
			n = e.data2
		}
		b := data[k : k+n]
		k += n
		blocks = append(blocks, b)
		ecs = append(ecs, rsRemainder(b, div))
	}
	var out []byte
	for i := 0; i < max(e.data1, e.data2); i++ {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := 0; i < e.ecPer; i++ {
		for _, ec := range ecs {
			out = append(out, ec[i])
		}
	}
	return out
}

// drawCodewords places the codewords in the zigzag, two columns at a time
// from the bottom right, skipping the vertical timing pattern.
func (s *symbol) drawCodewords(cw []byte) {
	i := 0
	for right := s.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		up := (right+1)&2 == 0
		for v := 0; v < s.size; v++ {
			row := v
			if up {
				row = s.size - 1 - v
			}
			for j := 0; j < 2; j++ {
				col := right - j
				if s.fn[row][col] || i >= len(cw)*8 {
					continue
				}
				s.mod[row][col] = cw[i>>3]>>(7-i&7)&1 == 1
				i++
			}
		}
	}
}

// applyMask flips the data modules where mask m says (twice undoes it).
func (s *symbol) applyMask(m int) {
	for r := 0; r < s.size; r++ {
		for c := 0; c < s.size; c++ {
			if s.fn[r][c] {
				continue
			}
			var flip bool
			switch m {
			case 0:
				flip = (r+c)%2 == 0
			case 1:
				flip = r%2 == 0
			case 2:
				flip = c%3 == 0
			case 3:
				flip = (r+c)%3 == 0
			case 4:
				flip = (r/2+c/3)%2 == 0
			case 5:
				flip = r*c%2+r*c%3 == 0
			case 6:
				flip = (r*c%2+r*c%3)%2 == 0
			case 7:
				flip = ((r+c)%2+r*c%3)%2 == 0
			}
			if flip {
				s.mod[r][c] = !s.mod[r][c]
			}
		}
	}
}

// penalty scores a masked symbol by the standard's four rules; the mask with
// the lowest is used. (Any mask makes a valid code: this only picks one
// that scanners read easily.)
func (s *symbol) penalty() int {
	n := s.size
	at := func(r, c int, cols bool) bool {
		if cols {
			return s.mod[c][r]
		}
		return s.mod[r][c]
	}
	score := 0
	for _, cols := range []bool{false, true} {
		for r := 0; r < n; r++ {
			run := 1
			for c := 1; c <= n; c++ {
				if c < n && at(r, c, cols) == at(r, c-1, cols) {
					run++
					continue
				}
				if run >= 5 {
					score += 3 + run - 5
				}
				run = 1
			}
			// 1:1:3:1:1 with four light modules on one side
			for c := 0; c+11 <= n; c++ {
				p := 0
				for k := 0; k < 11; k++ {
					if at(r, c+k, cols) {
						p |= 1 << (10 - k)
					}
				}
				if p == 0b10111010000 || p == 0b00001011101 {
					score += 40
				}
			}
		}
	}
	dark := 0
	for r := 0; r < n; r++ {
		for c := 0; c < n; c++ {
			if s.mod[r][c] {
				dark++
			}
			if r+1 < n && c+1 < n {
				v := s.mod[r][c]
				if s.mod[r][c+1] == v && s.mod[r+1][c] == v && s.mod[r+1][c+1] == v {
					score += 3
				}
			}
		}
	}
	pct := dark * 100 / (n * n)
	score += abs(pct-50) / 5 * 10
	return score
}

// Reed-Solomon over GF(256) with the polynomial x^8+x^4+x^3+x^2+1.

func gfMul(x, y byte) byte {
	var z byte
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ (z>>7)*0x1d
		z ^= (y >> i & 1) * x
	}
	return z
}

func rsDivisor(degree int) []byte {
	out := make([]byte, degree)
	out[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := range out {
			out[j] = gfMul(out[j], root)
			if j+1 < degree {
				out[j] ^= out[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return out
}

func rsRemainder(data, div []byte) []byte {
	out := make([]byte, len(div))
	for _, b := range data {
		f := b ^ out[0]
		copy(out, out[1:])
		out[len(out)-1] = 0
		for i, c := range div {
			out[i] ^= gfMul(c, f)
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Rows is the code as strings of '1' (dark) and '0', a row each, for the
// web page to draw.
func (c *Code) Rows() []string {
	out := make([]string, c.Size)
	for r, row := range c.Modules {
		b := make([]byte, c.Size)
		for i, d := range row {
			b[i] = '0'
			if d {
				b[i] = '1'
			}
		}
		out[r] = string(b)
	}
	return out
}
