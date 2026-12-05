package qr

import (
	"strings"
	"testing"
)

// TestQRMatrix reads the matrix of known addresses back without the encoder:
// the finder patterns, the format information (level M, with a valid BCH
// code) and the data codewords, which must hold the address in byte mode.
// The addresses give codes of one block (versions 2 and 3), whose data
// codewords are read in order.
func TestQRMatrix(t *testing.T) {
	for _, tc := range []struct {
		address string
		version int
	}{
		{"https://idp.example/device", 2},
		{"https://hub.example/register/8f3k2m", 3},
	} {
		c, err := Encode(tc.address)
		if err != nil {
			t.Fatalf("Encode(%q): %v", tc.address, err)
		}
		m := c.Matrix()
		size := 4*tc.version + 17
		if len(m) != size {
			t.Fatalf("%q: %d rows, want %d (version %d)", tc.address, len(m), size, tc.version)
		}
		for y, row := range m {
			if len(row) != size {
				t.Fatalf("%q: row %d has %d modules, want %d", tc.address, y, len(row), size)
			}
		}
		checkFinders(t, m)
		level, mask := readFormat(t, m)
		if level != levelM {
			t.Errorf("%q: error correction level bits %02b, want %02b (M)", tc.address, level, levelM)
		}
		if got := readByteMode(t, m, tc.version, mask); got != tc.address {
			t.Errorf("%q: the matrix holds %q", tc.address, got)
		}
	}
}

// TestQRMatrixIsACopy: changing the matrix a caller got changes the code of
// nobody else.
func TestQRMatrixIsACopy(t *testing.T) {
	c, err := Encode("https://idp.example/device")
	if err != nil {
		t.Fatal(err)
	}
	m := c.Matrix()
	m[0][0] = !m[0][0]
	if c.Matrix()[0][0] == m[0][0] {
		t.Error("Matrix returned the code's own rows")
	}
}

// TestQRTerminal parses the half-block drawing back into modules: the quiet
// zone is light, the code equals the matrix, the last half row is background.
func TestQRTerminal(t *testing.T) {
	c, err := Encode("https://idp.example/realms/minion/device?user_code=WDJB-MJHT")
	if err != nil {
		t.Fatal(err)
	}
	m := c.Matrix()
	n := len(m) + 2*QuietZone
	out := c.Terminal()
	if !strings.HasSuffix(out, "\n") {
		t.Fatal("the drawing does not end with a newline")
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if want := (n + 1) / 2; len(lines) != want {
		t.Fatalf("%d lines, want %d", len(lines), want)
	}
	// light[y][x] of the code with its quiet zone, plus the half row below.
	light := make([][]bool, 0, len(lines)*2)
	for i, line := range lines {
		var upper, lower []bool
		for _, r := range line {
			switch string(r) {
			case fullBlock:
				upper, lower = append(upper, true), append(lower, true)
			case upperHalf:
				upper, lower = append(upper, true), append(lower, false)
			case lowerHalf:
				upper, lower = append(upper, false), append(lower, true)
			case noBlock:
				upper, lower = append(upper, false), append(lower, false)
			default:
				t.Fatalf("line %d: unexpected character %q", i, r)
			}
		}
		if len(upper) != n {
			t.Fatalf("line %d has %d characters, want %d", i, len(upper), n)
		}
		light = append(light, upper, lower)
	}
	for x, l := range light[n] {
		if l {
			t.Fatalf("the half row below the quiet zone is light at %d", x)
		}
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			cx, cy := x-QuietZone, y-QuietZone
			want := true
			if cx >= 0 && cy >= 0 && cx < len(m) && cy < len(m) {
				want = !m[cy][cx]
			}
			if light[y][x] != want {
				t.Fatalf("module (%d, %d) of the drawing: light %v, want %v", x, y, light[y][x], want)
			}
		}
	}
}

// TestQRRefused: an empty text and a text too long for any QR code.
func TestQRRefused(t *testing.T) {
	for _, text := range []string{"", "https://idp.example/" + strings.Repeat("a", 3000)} {
		if c, err := Encode(text); err == nil {
			t.Errorf("Encode of %d bytes made a code of %d modules", len(text), len(c.Matrix()))
		}
	}
}

// TestQRLongAddress: a long address makes a larger code with the same finder
// patterns and level.
func TestQRLongAddress(t *testing.T) {
	address := "https://idp.example/realms/minion/protocol/openid-connect/auth/device?user_code=" + strings.Repeat("WDJB-MJHT", 20)
	c, err := Encode(address)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Matrix()
	if len(m) <= 4*3+17 || (len(m)-17)%4 != 0 {
		t.Fatalf("a code of %d modules for %d bytes", len(m), len(address))
	}
	checkFinders(t, m)
	if level, _ := readFormat(t, m); level != levelM {
		t.Errorf("error correction level bits %02b, want %02b (M)", level, levelM)
	}
}

// levelM is the format information value of error correction level M.
const levelM = 0b00

// checkFinders checks the three finder patterns and their light separators.
func checkFinders(t *testing.T, m [][]bool) {
	t.Helper()
	size := len(m)
	for _, o := range [][2]int{{0, 0}, {size - 7, 0}, {0, size - 7}} {
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				x, y := o[0]+dx, o[1]+dy
				if x < 0 || y < 0 || x >= size || y >= size {
					continue
				}
				d := max(abs(dx-3), abs(dy-3))
				want := d == 3 || d <= 1
				if m[y][x] != want {
					t.Fatalf("finder at %v: module (%d, %d) dark %v, want %v", o, x, y, m[y][x], want)
				}
			}
		}
	}
}

// readFormat reads the format information beside the top-left finder pattern
// and checks its BCH(15,5) code. It returns the level and the mask pattern.
func readFormat(t *testing.T, m [][]bool) (level, mask int) {
	t.Helper()
	bits := 0
	read := func(x, y int) {
		bits <<= 1
		if m[y][x] {
			bits |= 1
		}
	}
	for x := 0; x <= 5; x++ {
		read(x, 8)
	}
	read(7, 8)
	read(8, 8)
	read(8, 7)
	for y := 5; y >= 0; y-- {
		read(8, y)
	}
	bits ^= 0b101010000010010
	data := bits >> 10
	if want := data<<10 | bchRemainder(data<<10); bits != want {
		t.Fatalf("format information %015b is not a BCH code word (want %015b)", bits, want)
	}
	return data >> 3, data & 0b111
}

// bchRemainder is the remainder of v divided by the format generator
// x^10+x^8+x^5+x^4+x^2+x+1.
func bchRemainder(v int) int {
	const generator = 0b10100110111
	for i := 14; i >= 10; i-- {
		if v&(1<<i) != 0 {
			v ^= generator << (i - 10)
		}
	}
	return v
}

// readByteMode reads the data codewords of a code of one block in the
// placement order, unmasks them and returns the text of the first segment,
// which must be in byte mode.
func readByteMode(t *testing.T, m [][]bool, version, mask int) string {
	t.Helper()
	size := len(m)
	function := func(x, y int) bool {
		switch {
		case x <= 8 && y <= 8, x >= size-8 && y <= 8, x <= 8 && y >= size-8:
			return true // finders, separators, format information, dark module
		case x == 6 || y == 6:
			return true // timing patterns
		case version >= 2 && abs(x-(size-7)) <= 2 && abs(y-(size-7)) <= 2:
			return true // the one alignment pattern of versions 2 to 6
		}
		return false
	}
	masked := func(x, y int) bool {
		switch mask {
		case 0:
			return (x+y)%2 == 0
		case 1:
			return y%2 == 0
		case 2:
			return x%3 == 0
		case 3:
			return (x+y)%3 == 0
		case 4:
			return (y/2+x/3)%2 == 0
		case 5:
			return x*y%2+x*y%3 == 0
		case 6:
			return (x*y%2+x*y%3)%2 == 0
		default:
			return ((x+y)%2+x*y%3)%2 == 0
		}
	}
	var stream []bool
	up := true
	for right := size - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for i := 0; i < size; i++ {
			y := i
			if up {
				y = size - 1 - i
			}
			for x := right; x > right-2; x-- {
				if !function(x, y) {
					stream = append(stream, m[y][x] != masked(x, y))
				}
			}
		}
		up = !up
	}
	pos := 0
	take := func(n int) int {
		if pos+n > len(stream) {
			t.Fatalf("the data region ends at bit %d", len(stream))
		}
		v := 0
		for _, b := range stream[pos : pos+n] {
			v <<= 1
			if b {
				v |= 1
			}
		}
		pos += n
		return v
	}
	if mode := take(4); mode != 0b0100 {
		t.Fatalf("mode indicator %04b, want byte mode", mode)
	}
	text := make([]byte, take(8))
	for i := range text {
		text[i] = byte(take(8))
	}
	return string(text)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
