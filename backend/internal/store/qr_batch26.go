package store

import (
	"errors"
	"math"
)

// QR encoder byte-mode ECC M versi 1-10 stdlib saja:
// go.mod tidak punya library QR/font/gambar dan
// dependensi baru berbayar dilarang; legacy memakai
// uqr renderSVG ecc M border 0. Matriks hasil encoder
// ini QR sah (format bits sesuai mask terpilih);
// pilihan mask bisa beda dari uqr bila skor penalti
// seri/beda tafsir, isi terdekode sama. URL verifikasi
// lebih panjang dari kapasitas versi 10-M (213 byte)
// = error render -> caption saja + skip adminNotice
// persis jalur gagal gambar legacy (Q4).

type qrSpec26 struct {
	ecPerBlock int
	g1Blocks   int
	g1Data     int
	g2Blocks   int
	g2Data     int
	align      []int
	remainder  int
}

var qrSpecs26 = []qrSpec26{
	{10, 1, 16, 0, 0, nil, 0},               // V1
	{16, 1, 28, 0, 0, []int{6, 18}, 7},      // V2
	{26, 1, 44, 0, 0, []int{6, 22}, 7},      // V3
	{18, 2, 32, 0, 0, []int{6, 26}, 7},      // V4
	{24, 2, 43, 0, 0, []int{6, 30}, 7},      // V5
	{16, 4, 27, 0, 0, []int{6, 34}, 7},      // V6
	{18, 4, 31, 0, 0, []int{6, 22, 38}, 0},  // V7
	{22, 2, 38, 2, 39, []int{6, 24, 42}, 0}, // V8
	{22, 3, 36, 2, 37, []int{6, 26, 46}, 0}, // V9
	{26, 4, 43, 1, 44, []int{6, 28, 50}, 0}, // V10
}

func (sp qrSpec26) dataCodewords() int {
	return sp.g1Blocks*sp.g1Data + sp.g2Blocks*sp.g2Data
}

func (sp qrSpec26) byteCapacity(version int) int {
	countBits := 8
	if version >= 10 {
		countBits = 16
	}
	return (sp.dataCodewords()*8 - 4 - countBits) / 8
}

// gfExp26/gfLog26 GF(256) primitif 0x11d.
var gfExp26 [512]byte
var gfLog26 [256]byte

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp26[i] = byte(x)
		gfLog26[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		gfExp26[i] = gfExp26[i-255]
	}
}

func gfMul26(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp26[int(gfLog26[a])+int(gfLog26[b])]
}

// rsDivisor26 polinomial generator Reed-Solomon derajat n.
func rsDivisor26(n int) []byte {
	result := make([]byte, n)
	result[n-1] = 1
	root := byte(1)
	for i := 0; i < n; i++ {
		for j := range result {
			result[j] = gfMul26(result[j], root)
			if j+1 < len(result) {
				result[j] ^= result[j+1]
			}
		}
		root = gfMul26(root, 0x02)
	}
	return result
}

func rsRemainder26(data, divisor []byte) []byte {
	result := make([]byte, len(divisor))
	for _, b := range data {
		factor := b ^ result[0]
		copy(result, result[1:])
		result[len(result)-1] = 0
		for i, coef := range divisor {
			result[i] ^= gfMul26(coef, factor)
		}
	}
	return result
}

type bitBuffer26 struct{ bits []bool }

func (b *bitBuffer26) appendBits(val, length int) {
	for i := length - 1; i >= 0; i-- {
		b.bits = append(b.bits, (val>>i)&1 == 1)
	}
}

// encodeQR26 matriks modul (true=gelap) tanpa border.
func encodeQR26(text string) ([][]bool, error) {
	data := []byte(text)
	version := 0
	var spec qrSpec26
	for i, sp := range qrSpecs26 {
		if len(data) <= sp.byteCapacity(i+1) {
			version, spec = i+1, sp
			break
		}
	}
	if version == 0 {
		return nil, errors.New("isi QR melebihi kapasitas versi 10-M")
	}
	bb := &bitBuffer26{}
	bb.appendBits(0b0100, 4)
	if version >= 10 {
		bb.appendBits(len(data), 16)
	} else {
		bb.appendBits(len(data), 8)
	}
	for _, c := range data {
		bb.appendBits(int(c), 8)
	}
	capacityBits := spec.dataCodewords() * 8
	terminator := capacityBits - len(bb.bits)
	if terminator > 4 {
		terminator = 4
	}
	bb.appendBits(0, terminator)
	for len(bb.bits)%8 != 0 {
		bb.appendBits(0, 1)
	}
	for pad := 0xEC; len(bb.bits) < capacityBits; pad ^= 0xEC ^ 0x11 {
		bb.appendBits(pad, 8)
	}
	dataCW := make([]byte, spec.dataCodewords())
	for i, bit := range bb.bits {
		if bit {
			dataCW[i/8] |= 1 << (7 - i%8)
		}
	}
	// Blok + EC + interleave.
	type block struct{ data, ec []byte }
	var blocks []block
	divisor := rsDivisor26(spec.ecPerBlock)
	offset := 0
	for _, group := range [][2]int{
		{spec.g1Blocks, spec.g1Data},
		{spec.g2Blocks, spec.g2Data}} {
		for i := 0; i < group[0]; i++ {
			chunk := dataCW[offset : offset+group[1]]
			offset += group[1]
			blocks = append(blocks, block{chunk,
				rsRemainder26(chunk, divisor)})
		}
	}
	var finalBits []bool
	maxData := spec.g1Data
	if spec.g2Data > maxData {
		maxData = spec.g2Data
	}
	for i := 0; i < maxData; i++ {
		for _, bl := range blocks {
			if i < len(bl.data) {
				for j := 7; j >= 0; j-- {
					finalBits = append(finalBits,
						(bl.data[i]>>j)&1 == 1)
				}
			}
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for _, bl := range blocks {
			for j := 7; j >= 0; j-- {
				finalBits = append(finalBits,
					(bl.ec[i]>>j)&1 == 1)
			}
		}
	}
	for i := 0; i < spec.remainder; i++ {
		finalBits = append(finalBits, false)
	}
	return drawQR26(version, spec, finalBits), nil
}

func drawQR26(version int, spec qrSpec26,
	dataBits []bool) [][]bool {
	size := version*4 + 17
	modules := make([][]bool, size)
	isFunc := make([][]bool, size)
	for i := range modules {
		modules[i] = make([]bool, size)
		isFunc[i] = make([]bool, size)
	}
	setFunc := func(x, y int, dark bool) {
		if 0 <= x && x < size && 0 <= y && y < size {
			modules[y][x] = dark
			isFunc[y][x] = true
		}
	}
	// Timing.
	for i := 0; i < size; i++ {
		setFunc(6, i, i%2 == 0)
		setFunc(i, 6, i%2 == 0)
	}
	// Finder + separator.
	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				dist := maxInt26(absInt26(dx), absInt26(dy))
				setFunc(cx+dx, cy+dy, dist != 2 && dist != 4)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(size-4, 3)
	drawFinder(3, size-4)
	// Alignment.
	for _, ay := range spec.align {
		for _, ax := range spec.align {
			if (ax == spec.align[0] && ay == spec.align[0]) ||
				(ax == spec.align[0] && ay == spec.align[len(spec.align)-1]) ||
				(ax == spec.align[len(spec.align)-1] && ay == spec.align[0]) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					setFunc(ax+dx, ay+dy,
						maxInt26(absInt26(dx), absInt26(dy)) != 1)
				}
			}
		}
	}
	// Reserve format bits (diisi per mask) + dark module.
	drawFormat := func(mask int) {
		data := mask // ECC M indikator 00
		rem := data
		for i := 0; i < 10; i++ {
			rem = (rem << 1) ^ ((rem >> 9) * 0x537)
		}
		bits := ((data << 10) | (rem & 0x3FF)) ^ 0x5412
		getBit := func(i int) bool { return (bits>>i)&1 == 1 }
		for i := 0; i <= 5; i++ {
			setFunc(8, i, getBit(i))
		}
		setFunc(8, 7, getBit(6))
		setFunc(8, 8, getBit(7))
		setFunc(7, 8, getBit(8))
		for i := 9; i < 15; i++ {
			setFunc(14-i, 8, getBit(i))
		}
		for i := 0; i < 8; i++ {
			setFunc(size-1-i, 8, getBit(i))
		}
		for i := 8; i < 15; i++ {
			setFunc(8, size-15+i, getBit(i))
		}
		setFunc(8, size-8, true)
	}
	drawFormat(0)
	// Version info.
	if version >= 7 {
		rem := version
		for i := 0; i < 12; i++ {
			rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
		}
		bits := version<<12 | (rem & 0xFFF)
		for i := 0; i < 18; i++ {
			bit := (bits>>i)&1 == 1
			setFunc(size-11+i%3, i/3, bit)
			setFunc(i/3, size-11+i%3, bit)
		}
	}
	// Data zigzag dari kanan bawah, lewati kolom timing.
	i := 0
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				upward := ((right+1)/2)%2 == 0
				y := vert
				if upward {
					y = size - 1 - vert
				}
				if !isFunc[y][x] && i < len(dataBits) {
					modules[y][x] = dataBits[i]
					i++
				}
			}
		}
	}
	// Pilih mask skor penalti terkecil.
	bestMask, bestScore := 0, math.MaxInt32
	var best [][]bool
	for mask := 0; mask < 8; mask++ {
		candidate := make([][]bool, size)
		for y := range modules {
			candidate[y] = append([]bool(nil), modules[y]...)
			for x := range candidate[y] {
				if !isFunc[y][x] && maskBit26(mask, x, y) {
					candidate[y][x] = !candidate[y][x]
				}
			}
		}
		// Format bits kandidat ditulis ke salinan.
		saved := modules
		modules = candidate
		drawFormat(mask)
		modules = saved
		score := penaltyQR26(candidate)
		if score < bestScore {
			bestScore, bestMask, best = score, mask, candidate
		}
	}
	_ = bestMask
	return best
}

func maskBit26(mask, x, y int) bool {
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
		return (x/3+y/2)%2 == 0
	case 5:
		return (x*y)%2+(x*y)%3 == 0
	case 6:
		return ((x*y)%2+(x*y)%3)%2 == 0
	default:
		return ((x+y)%2+(x*y)%3)%2 == 0
	}
}

func penaltyQR26(m [][]bool) int {
	size := len(m)
	score := 0
	// Aturan 1: run >=5 baris/kolom.
	for y := 0; y < size; y++ {
		runColor, runLen := m[y][0], 1
		for x := 1; x < size; x++ {
			if m[y][x] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + runLen - 5
				}
				runColor, runLen = m[y][x], 1
			}
		}
		if runLen >= 5 {
			score += 3 + runLen - 5
		}
	}
	for x := 0; x < size; x++ {
		runColor, runLen := m[0][x], 1
		for y := 1; y < size; y++ {
			if m[y][x] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + runLen - 5
				}
				runColor, runLen = m[y][x], 1
			}
		}
		if runLen >= 5 {
			score += 3 + runLen - 5
		}
	}
	// Aturan 2: blok 2x2 sewarna.
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			if m[y][x] == m[y][x+1] && m[y][x] == m[y+1][x] &&
				m[y][x] == m[y+1][x+1] {
				score += 3
			}
		}
	}
	// Aturan 3: pola finder-like dengan ruang terang 4.
	pattern := []bool{true, false, true, true, true, false, true}
	matchAt := func(get func(int) bool, start int) bool {
		for i, want := range pattern {
			if get(start+i) != want {
				return false
			}
		}
		return true
	}
	lightRun := func(get func(int) bool, from, to int) bool {
		for i := from; i < to; i++ {
			if i >= 0 && i < size && get(i) {
				return false
			}
		}
		return true
	}
	for y := 0; y < size; y++ {
		get := func(x int) bool { return m[y][x] }
		for x := 0; x+7 <= size; x++ {
			if matchAt(get, x) &&
				(lightRun(get, x-4, x) ||
					lightRun(get, x+7, x+11)) {
				score += 40
			}
		}
	}
	for x := 0; x < size; x++ {
		get := func(y int) bool { return m[y][x] }
		for y := 0; y+7 <= size; y++ {
			if matchAt(get, y) &&
				(lightRun(get, y-4, y) ||
					lightRun(get, y+7, y+11)) {
				score += 40
			}
		}
	}
	// Aturan 4: proporsi modul gelap.
	dark := 0
	for _, row := range m {
		for _, cell := range row {
			if cell {
				dark++
			}
		}
	}
	total := size * size
	percent := float64(dark) * 100 / float64(total)
	deviation := math.Abs(percent-50) / 5
	score += int(math.Floor(deviation)) * 10
	return score
}

func absInt26(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func maxInt26(a, b int) int {
	if a > b {
		return a
	}
	return b
}
