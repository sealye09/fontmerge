package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// cffStandardStringCount 是 CFF1 预定义字符串数量；自定义字符串的 SID
// 从这里开始编号。
const cffStandardStringCount = 391

// buildCFFTable 把已编码的 Type 2 charstring 组装成一张 CID-keyed CFF1
// 表。输出字体只有一个 Font DICT（FDArray 仅含一项），所有字形共用它。
// 轮廓坐标直接使用字体单位，并通过 FontMatrix(1/upem) 换算到 em 方框。
func buildCFFTable(upem int, bbox [4]int16, psName string, charStrings [][]byte) ([]byte, error) {
	n := len(charStrings)
	if n == 0 {
		return nil, errors.New("CFF 至少需要一个字形")
	}
	if n > 0xFFFF {
		return nil, errors.New("CFF 字形数超过上限")
	}
	if psName == "" {
		psName = "FontMerge"
	}
	glyphs := make([][]byte, n)
	for i, cs := range charStrings {
		if len(cs) == 0 {
			cs = []byte{14} // endchar
		}
		glyphs[i] = cs
	}

	header := []byte{1, 0, 4, 4}
	nameIndex := cffIndex([][]byte{[]byte(psName)})
	// ROS 使用自定义字符串 "Adobe" / "Identity"。
	stringIndex := cffIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIndex := []byte{0, 0}
	charStringsIndex := cffIndex(glyphs)
	charset := buildCFFCharset(n)
	fdSelect := buildCFFFDSelect(n)
	private := buildCFFPrivateDict()

	// Top DICT 与 Font DICT 的偏移都用固定 5 字节编码，因此可以先算出
	// 各段长度，再回填真实偏移而不改变 DICT 长度。
	topPlaceholder := buildCFFTopDict(bbox, 0, 0, 0, 0, n)
	topIndexLen := len(cffIndex([][]byte{topPlaceholder}))

	charStringsOff := len(header) + len(nameIndex) + topIndexLen + len(stringIndex) + len(gsubrIndex)
	charsetOff := charStringsOff + len(charStringsIndex)
	fdSelectOff := charsetOff + len(charset)

	fdDictPlaceholder := buildCFFFontDict(upem, 0)
	fdArrayLen := len(cffIndex([][]byte{fdDictPlaceholder}))
	fdArrayOff := fdSelectOff + len(fdSelect)
	privateOff := fdArrayOff + fdArrayLen

	top := buildCFFTopDict(bbox, charsetOff, charStringsOff, fdArrayOff, fdSelectOff, n)
	if len(top) != len(topPlaceholder) {
		return nil, errors.New("CFF Top DICT 长度不稳定")
	}
	topIndex := cffIndex([][]byte{top})

	fdDict := buildCFFFontDict(upem, privateOff)
	if len(fdDict) != len(fdDictPlaceholder) {
		return nil, errors.New("CFF Font DICT 长度不稳定")
	}
	fdArray := cffIndex([][]byte{fdDict})
	if len(fdArray) != fdArrayLen {
		return nil, errors.New("CFF FDArray 长度不稳定")
	}

	out := make([]byte, 0, privateOff+len(private))
	out = append(out, header...)
	out = append(out, nameIndex...)
	out = append(out, topIndex...)
	out = append(out, stringIndex...)
	out = append(out, gsubrIndex...)
	out = append(out, charStringsIndex...)
	out = append(out, charset...)
	out = append(out, fdSelect...)
	out = append(out, fdArray...)
	out = append(out, private...)
	return out, nil
}

// cffIndex 按 CFF INDEX 结构编码项目，自动选择最小偏移宽度。
func cffIndex(items [][]byte) []byte {
	if len(items) == 0 {
		return []byte{0, 0}
	}
	offsets := make([]uint32, len(items)+1)
	offsets[0] = 1
	var data []byte
	for i, it := range items {
		data = append(data, it...)
		offsets[i+1] = uint32(len(data)) + 1
	}
	offSize := 1
	switch maxOff := offsets[len(offsets)-1]; {
	case maxOff > 0xFFFFFF:
		offSize = 4
	case maxOff > 0xFFFF:
		offSize = 3
	case maxOff > 0xFF:
		offSize = 2
	}
	out := make([]byte, 0, 3+len(offsets)*offSize+len(data))
	out = binary.BigEndian.AppendUint16(out, uint16(len(items)))
	out = append(out, byte(offSize))
	for _, off := range offsets {
		var buf [4]byte
		binary.BigEndian.PutUint32(buf[:], off)
		out = append(out, buf[4-offSize:]...)
	}
	return append(out, data...)
}

// buildCFFCharset 生成 CID-keyed 的 charset：字形 i 的 CID 就是 i。
// 使用 format 1 的连续区间（nLeft 为 Card8），每个区间最多 256 个字形；
// 区间数量由字形总数隐式决定，没有单独的计数字段。
func buildCFFCharset(numGlyphs int) []byte {
	if numGlyphs <= 1 {
		return []byte{0} // format 0，只有 .notdef
	}
	out := []byte{1}
	for first := 1; first < numGlyphs; {
		count := numGlyphs - first
		if count > 256 {
			count = 256
		}
		out = binary.BigEndian.AppendUint16(out, uint16(first))
		out = append(out, byte(count-1))
		first += count
	}
	return out
}

// buildCFFFDSelect 生成只有一个 FD 的 FDSelect（format 3 最紧凑）。
func buildCFFFDSelect(numGlyphs int) []byte {
	out := []byte{3, 0, 1, 0, 0, 0} // format、nRanges、首个字形、FD
	return binary.BigEndian.AppendUint16(out, uint16(numGlyphs))
}

// buildCFFPrivateDict 生成不含局部子程序的 Private DICT；宽度由 hmtx
// 决定，这里显式写 0。
func buildCFFPrivateDict() []byte {
	out := appendCFFInt(nil, 0) // defaultWidthX
	out = append(out, 20)
	out = appendCFFInt(out, 0) // nominalWidthX
	return append(out, 21)
}

// buildCFFFontDict 生成 FDArray 中的 Font DICT。upem 不是 1000 时写入
// FontMatrix，让轮廓坐标按字体单位解释。
func buildCFFFontDict(upem, privateOff int) []byte {
	var out []byte
	if upem > 0 && upem != 1000 {
		scale := 1 / float64(upem)
		out = appendCFFReal(out, scale)
		out = appendCFFInt(out, 0)
		out = appendCFFInt(out, 0)
		out = appendCFFReal(out, scale)
		out = appendCFFInt(out, 0)
		out = appendCFFInt(out, 0)
		out = append(out, 12, 7) // FontMatrix
	}
	out = appendCFFInt(out, int32(len(buildCFFPrivateDict())))
	out = appendCFFLongInt(out, int32(privateOff))
	return append(out, 18) // Private
}

// buildCFFTopDict 生成 CID-keyed 的 Top DICT。
func buildCFFTopDict(bbox [4]int16, charsetOff, charStringsOff, fdArrayOff, fdSelectOff, numGlyphs int) []byte {
	var out []byte
	// ROS：registry "Adobe"、ordering "Identity"、supplement 0。
	out = appendCFFInt(out, cffStandardStringCount)
	out = appendCFFInt(out, cffStandardStringCount+1)
	out = appendCFFInt(out, 0)
	out = append(out, 12, 30)
	// CIDCount
	out = appendCFFInt(out, int32(numGlyphs))
	out = append(out, 12, 34)
	// FontBBox
	for _, v := range bbox {
		out = appendCFFInt(out, int32(v))
	}
	out = append(out, 5)
	out = appendCFFLongInt(out, int32(charsetOff))
	out = append(out, 15)
	out = appendCFFLongInt(out, int32(charStringsOff))
	out = append(out, 17)
	out = appendCFFLongInt(out, int32(fdArrayOff))
	out = append(out, 12, 36)
	out = appendCFFLongInt(out, int32(fdSelectOff))
	return append(out, 12, 37)
}

// appendCFFInt 按 Type 2 charstring / DICT 的数字规则追加一个整数。
func appendCFFInt(dst []byte, v int32) []byte {
	switch {
	case v >= -107 && v <= 107:
		return append(dst, byte(v+139))
	case v >= 108 && v <= 1131:
		d := v - 108
		return append(dst, byte(247+d/256), byte(d%256))
	case v >= -1131 && v <= -108:
		d := -v - 108
		return append(dst, byte(251+d/256), byte(d%256))
	default:
		return append(dst, 28, byte(uint16(v)>>8), byte(uint16(v)))
	}
}

// appendCFFLongInt 固定使用 5 字节整数编码，保证 DICT 长度可预测。
func appendCFFLongInt(dst []byte, v int32) []byte {
	return append(dst, 29, byte(uint32(v)>>24), byte(uint32(v)>>16), byte(uint32(v)>>8), byte(v))
}

// appendCFFReal 用 CFF 实数（操作数 30）编码浮点数。
func appendCFFReal(dst []byte, v float64) []byte {
	s := strconv.FormatFloat(v, 'g', -1, 64)
	s = strings.ReplaceAll(s, "e-", "E-")
	s = strings.ReplaceAll(s, "e+", "E")
	s = strings.ReplaceAll(s, "e", "E")
	s = strings.TrimPrefix(s, "+")
	nibbles := make([]byte, 0, len(s)+2)
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			nibbles = append(nibbles, byte(r-'0'))
		case r == '.':
			nibbles = append(nibbles, 0xA)
		case r == 'E':
			nibbles = append(nibbles, 0xB)
		case r == '-':
			nibbles = append(nibbles, 0xE)
		}
	}
	nibbles = append(nibbles, 0xF)
	if len(nibbles)%2 != 0 {
		nibbles = append(nibbles, 0xF)
	}
	dst = append(dst, 30)
	for i := 0; i < len(nibbles); i += 2 {
		dst = append(dst, nibbles[i]<<4|nibbles[i+1])
	}
	return dst
}

// cffEmitter 把线段和三次曲线缓冲成 Type 2 操作，减少操作符开销。
type cffEmitter struct {
	out     []byte
	pending []int32
	kind    byte // 5 = rlineto，8 = rrcurveto
}

const cffMaxStack = 48

func (e *cffEmitter) flush() {
	if e.kind == 0 || len(e.pending) == 0 {
		e.kind, e.pending = 0, e.pending[:0]
		return
	}
	for _, v := range e.pending {
		e.out = appendCFFInt(e.out, v)
	}
	e.out = append(e.out, e.kind)
	e.pending = e.pending[:0]
	e.kind = 0
}

func (e *cffEmitter) move(dx, dy int32) {
	e.flush()
	switch {
	case dy == 0:
		e.out = appendCFFInt(e.out, dx)
		e.out = append(e.out, 22) // hmoveto
	case dx == 0:
		e.out = appendCFFInt(e.out, dy)
		e.out = append(e.out, 4) // vmoveto
	default:
		e.out = appendCFFInt(e.out, dx)
		e.out = appendCFFInt(e.out, dy)
		e.out = append(e.out, 21) // rmoveto
	}
}

func (e *cffEmitter) line(dx, dy int32) {
	if dx == 0 && dy == 0 {
		return
	}
	if e.kind != 5 {
		e.flush()
		e.kind = 5
	}
	if len(e.pending)+2 > cffMaxStack {
		e.flush()
		e.kind = 5
	}
	e.pending = append(e.pending, dx, dy)
}

func (e *cffEmitter) curve(dx1, dy1, dx2, dy2, dx3, dy3 int32) {
	if e.kind != 8 {
		e.flush()
		e.kind = 8
	}
	if len(e.pending)+6 > cffMaxStack {
		e.flush()
		e.kind = 8
	}
	e.pending = append(e.pending, dx1, dy1, dx2, dy2, dx3, dy3)
}

// encodeCFFGlyph 把 TrueType 二次轮廓编码成 Type 2 charstring。
func encodeCFFGlyph(cs Contours) ([]byte, error) {
	var e cffEmitter
	curX, curY := int32(0), int32(0)
	for _, ct := range cs {
		pts := cffContourPoints(ct)
		if len(pts) == 0 {
			continue
		}
		start := pts[0]
		if err := cffCheckDelta(start.X - curX); err != nil {
			return nil, err
		}
		if err := cffCheckDelta(start.Y - curY); err != nil {
			return nil, err
		}
		e.move(start.X-curX, start.Y-curY)
		curX, curY = start.X, start.Y

		for i := 1; i < len(pts); {
			p := pts[i]
			if p.On {
				if err := cffCheckDelta(p.X - curX); err != nil {
					return nil, err
				}
				if err := cffCheckDelta(p.Y - curY); err != nil {
					return nil, err
				}
				e.line(p.X-curX, p.Y-curY)
				curX, curY = p.X, p.Y
				i++
				continue
			}
			var end Point
			if i+1 < len(pts) {
				next := pts[i+1]
				if next.On {
					end = next
					i += 2
				} else {
					// 连续控制点：隐式中点作为曲线终点。
					end = Point{X: (p.X + next.X) / 2, Y: (p.Y + next.Y) / 2, On: true}
					i++
				}
			} else {
				// 末点是控制点：曲线闭合回轮廓起点。
				end = pts[0]
				i++
			}
			c1x, c1y, c2x, c2y := cffQuadToCubic(curX, curY, p.X, p.Y, end.X, end.Y)
			for _, d := range []int32{c1x - curX, c1y - curY, c2x - c1x, c2y - c1y, end.X - c2x, end.Y - c2y} {
				if err := cffCheckDelta(d); err != nil {
					return nil, err
				}
			}
			e.curve(c1x-curX, c1y-curY, c2x-c1x, c2y-c1y, end.X-c2x, end.Y-c2y)
			curX, curY = end.X, end.Y
		}
	}
	e.flush()
	return append(e.out, 14), nil // endchar
}

func cffCheckDelta(v int32) error {
	if v < -32768 || v > 32767 {
		return fmt.Errorf("CFF 相邻点坐标差 %d 超出范围", v)
	}
	return nil
}

// cffQuadToCubic 把一段二次贝塞尔曲线精确提升为三次曲线。
func cffQuadToCubic(x0, y0, cx, cy, x1, y1 int32) (c1x, c1y, c2x, c2y int32) {
	c1x = x0 + int32(math.Round(float64(cx-x0)*2/3))
	c1y = y0 + int32(math.Round(float64(cy-y0)*2/3))
	c2x = x1 + int32(math.Round(float64(cx-x1)*2/3))
	c2y = y1 + int32(math.Round(float64(cy-y1)*2/3))
	return c1x, c1y, c2x, c2y
}

// cffContourPoints 把轮廓旋转到以在曲线点开头；全部是控制点时在首尾
// 之间插入隐式起点。
func cffContourPoints(ct []Point) []Point {
	n := len(ct)
	if n == 0 {
		return nil
	}
	start := -1
	for i := range ct {
		if ct[i].On {
			start = i
			break
		}
	}
	if start < 0 {
		mid := Point{X: (ct[n-1].X + ct[0].X) / 2, Y: (ct[n-1].Y + ct[0].Y) / 2, On: true}
		out := make([]Point, 0, n+1)
		out = append(out, mid)
		return append(out, ct...)
	}
	if start == 0 {
		return ct
	}
	out := make([]Point, 0, n)
	out = append(out, ct[start:]...)
	return append(out, ct[:start]...)
}

// contoursBBox 计算轮廓包围盒；没有点时 ok=false。
func contoursBBox(cs Contours) (xMin, yMin, xMax, yMax int16, ok bool) {
	x0, y0 := int32(math.MaxInt32), int32(math.MaxInt32)
	x1, y1 := int32(math.MinInt32), int32(math.MinInt32)
	for _, ct := range cs {
		for _, p := range ct {
			x0 = min(x0, p.X)
			y0 = min(y0, p.Y)
			x1 = max(x1, p.X)
			y1 = max(y1, p.Y)
			ok = true
		}
	}
	if !ok {
		return 0, 0, 0, 0, false
	}
	return int16(clampI16(int(x0))), int16(clampI16(int(y0))),
		int16(clampI16(int(x1))), int16(clampI16(int(y1))), true
}
