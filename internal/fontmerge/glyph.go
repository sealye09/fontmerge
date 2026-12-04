package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Point 是字形轮廓上的一个点，坐标是字体单位（y 轴向上）。
type Point struct {
	X, Y int32
	On   bool // 是否在曲线上
}

// Contours 是一个字形的全部闭合轮廓。
type Contours [][]Point

// 复合字形组件标志（OpenType 规范）。
const (
	compArg1And2AreWords        = 0x0001
	compArgsAreXYValues         = 0x0002
	compHaveScale               = 0x0008
	compMoreComponents          = 0x0020
	compHaveXAndYScale          = 0x0040
	compHaveTwoByTwo            = 0x0080
	compScaledComponentOffset   = 0x0800
	compUnscaledComponentOffset = 0x1000
)

// glyphReader 缓存 loca/glyf，避免解析每个字形时重复读取表头。
type glyphReader struct {
	f    *Font
	loca []uint32
	glyf []byte
}

func newGlyphReader(f *Font) (*glyphReader, error) {
	loca, err := f.loca()
	if err != nil {
		return nil, err
	}
	return &glyphReader{f: f, loca: loca, glyf: f.Table("glyf")}, nil
}

// contours 返回字形的轮廓，复合字形会被递归展开为简单轮廓。
// 展开后的点坐标仍在该字形自身的坐标系中。
func (r *glyphReader) contours(gid int) (Contours, error) {
	return r.contoursDepth(gid, nil, 0)
}

func (r *glyphReader) contoursDepth(gid int, stack map[int]bool, depth int) (Contours, error) {
	if gid < 0 || gid+1 >= len(r.loca) {
		return nil, fmt.Errorf("字形编号越界: %d", gid)
	}
	if depth > 16 {
		return nil, errors.New("复合字形嵌套过深")
	}
	if stack == nil {
		stack = make(map[int]bool, 8)
	}
	if stack[gid] {
		return nil, fmt.Errorf("复合字形循环引用: %d", gid)
	}
	start, end := int(r.loca[gid]), int(r.loca[gid+1])
	if start == end {
		return nil, nil // 空字形（如空格）
	}
	if start+10 > len(r.glyf) || end > len(r.glyf) || end <= start {
		return nil, fmt.Errorf("字形数据越界: %d", gid)
	}
	g := r.glyf[start:end]
	n := int16(binary.BigEndian.Uint16(g[:2]))
	if n >= 0 {
		return parseSimpleGlyph(g, int(n))
	}

	stack[gid] = true
	defer delete(stack, gid)

	var assembled Contours
	pos := 10
	for {
		if pos+4 > len(g) {
			return nil, fmt.Errorf("复合字形 %d 组件被截断", gid)
		}
		flags := binary.BigEndian.Uint16(g[pos:])
		compGID := int(binary.BigEndian.Uint16(g[pos+2:]))
		pos += 4

		var arg1, arg2 int32
		if flags&compArg1And2AreWords != 0 {
			if pos+4 > len(g) {
				return nil, errors.New("复合字形参数被截断")
			}
			arg1 = int32(int16(binary.BigEndian.Uint16(g[pos:])))
			arg2 = int32(int16(binary.BigEndian.Uint16(g[pos+2:])))
			pos += 4
		} else {
			if pos+2 > len(g) {
				return nil, errors.New("复合字形参数被截断")
			}
			arg1 = int32(int8(g[pos]))
			arg2 = int32(int8(g[pos+1]))
			pos += 2
		}

		a, b, c, d := 1.0, 0.0, 0.0, 1.0
		switch {
		case flags&compHaveScale != 0:
			if pos+2 > len(g) {
				return nil, errors.New("复合字形缩放参数被截断")
			}
			a = f2dot14(g[pos:])
			d = a
			pos += 2
		case flags&compHaveXAndYScale != 0:
			if pos+4 > len(g) {
				return nil, errors.New("复合字形缩放参数被截断")
			}
			a = f2dot14(g[pos:])
			d = f2dot14(g[pos+2:])
			pos += 4
		case flags&compHaveTwoByTwo != 0:
			if pos+8 > len(g) {
				return nil, errors.New("复合字形变换参数被截断")
			}
			a = f2dot14(g[pos:])
			b = f2dot14(g[pos+2:])
			c = f2dot14(g[pos+4:])
			d = f2dot14(g[pos+6:])
			pos += 8
		}

		child, err := r.contoursDepth(compGID, stack, depth+1)
		if err != nil {
			return nil, err
		}
		// 先应用 2x2 变换（不含偏移）。
		for _, ct := range child {
			for i := range ct {
				x, y := float64(ct[i].X), float64(ct[i].Y)
				ct[i].X = int32(math.Round(a*x + c*y))
				ct[i].Y = int32(math.Round(b*x + d*y))
			}
		}
		var e, ff float64
		if flags&compArgsAreXYValues != 0 {
			e, ff = float64(arg1), float64(arg2)
			if flags&compScaledComponentOffset != 0 && flags&compUnscaledComponentOffset == 0 {
				e, ff = a*e+c*ff, b*e+d*ff
			}
		} else {
			// 点匹配：组件第 arg1 个点对齐到已装配字形的第 arg2 个点。
			if arg1 < 0 || arg2 < 0 {
				return nil, errors.New("复合字形点匹配参数非法")
			}
			childPts := flatten(child)
			parentPts := flatten(assembled)
			if int(arg1) >= len(childPts) || int(arg2) >= len(parentPts) {
				return nil, errors.New("复合字形点匹配越界")
			}
			e = float64(parentPts[arg2].X - childPts[arg1].X)
			ff = float64(parentPts[arg2].Y - childPts[arg1].Y)
		}
		if e != 0 || ff != 0 {
			dx, dy := int32(math.Round(e)), int32(math.Round(ff))
			for _, ct := range child {
				for i := range ct {
					ct[i].X += dx
					ct[i].Y += dy
				}
			}
		}
		assembled = append(assembled, child...)
		if flags&compMoreComponents == 0 {
			break
		}
	}
	return assembled, nil
}

// parseSimpleGlyph 解析非复合字形。
func parseSimpleGlyph(g []byte, n int) (Contours, error) {
	if n == 0 {
		return nil, nil
	}
	if n > 32767 {
		return nil, fmt.Errorf("轮廓数量异常: %d", n)
	}
	if 10+n*2+2 > len(g) {
		return nil, errors.New("字形轮廓表被截断")
	}
	endPts := make([]int, n)
	for i := 0; i < n; i++ {
		endPts[i] = int(binary.BigEndian.Uint16(g[10+i*2:]))
	}
	for i := 1; i < n; i++ {
		if endPts[i] <= endPts[i-1] {
			return nil, errors.New("轮廓终点不是递增的")
		}
	}
	numPts := endPts[n-1] + 1
	if numPts <= 0 || numPts > 65535 {
		return nil, fmt.Errorf("字形点数异常: %d", numPts)
	}
	pos := 10 + n*2
	insLen := int(binary.BigEndian.Uint16(g[pos:]))
	pos += 2 + insLen
	flags := make([]byte, numPts)
	const repeat = 0x08
	for i := 0; i < numPts; {
		if pos >= len(g) {
			return nil, errors.New("字形标志被截断")
		}
		fl := g[pos]
		pos++
		flags[i] = fl
		i++
		if fl&repeat != 0 {
			if pos >= len(g) {
				return nil, errors.New("字形标志重复次数被截断")
			}
			rep := int(g[pos])
			pos++
			if i+rep > numPts {
				return nil, errors.New("字形标志重复次数越界")
			}
			for j := 0; j < rep; j++ {
				flags[i] = fl
				i++
			}
		}
	}
	xs := make([]int32, numPts)
	ys := make([]int32, numPts)
	var x int32
	for i := 0; i < numPts; i++ {
		fl := flags[i]
		switch {
		case fl&0x02 != 0: // X_SHORT_VECTOR
			if pos >= len(g) {
				return nil, errors.New("字形 X 坐标被截断")
			}
			d := int32(g[pos])
			pos++
			if fl&0x10 == 0 {
				d = -d
			}
			x += d
		case fl&0x10 == 0: // 不是 SAME，读 int16
			if pos+2 > len(g) {
				return nil, errors.New("字形 X 坐标被截断")
			}
			x += int32(int16(binary.BigEndian.Uint16(g[pos:])))
			pos += 2
		}
		xs[i] = x
	}
	var y int32
	for i := 0; i < numPts; i++ {
		fl := flags[i]
		switch {
		case fl&0x04 != 0:
			if pos >= len(g) {
				return nil, errors.New("字形 Y 坐标被截断")
			}
			d := int32(g[pos])
			pos++
			if fl&0x20 == 0 {
				d = -d
			}
			y += d
		case fl&0x20 == 0:
			if pos+2 > len(g) {
				return nil, errors.New("字形 Y 坐标被截断")
			}
			y += int32(int16(binary.BigEndian.Uint16(g[pos:])))
			pos += 2
		}
		ys[i] = y
	}
	cs := make(Contours, n)
	start := 0
	for i, end := range endPts {
		if end < start || end >= numPts {
			return nil, errors.New("字形轮廓终点越界")
		}
		ct := make([]Point, 0, end-start+1)
		for j := start; j <= end; j++ {
			ct = append(ct, Point{X: xs[j], Y: ys[j], On: flags[j]&1 != 0})
		}
		cs[i] = ct
		start = end + 1
	}
	return cs, nil
}

func f2dot14(b []byte) float64 {
	return float64(int16(binary.BigEndian.Uint16(b))) / 16384.0
}

func flatten(cs Contours) []Point {
	n := 0
	for _, ct := range cs {
		n += len(ct)
	}
	out := make([]Point, 0, n)
	for _, ct := range cs {
		out = append(out, ct...)
	}
	return out
}

// scaleContours 按比例缩放轮廓（补充字体与基础字体 upem 不同时使用）。
func scaleContours(cs Contours, s float64) Contours {
	if s == 1 {
		return cs
	}
	for _, ct := range cs {
		for i := range ct {
			ct[i].X = int32(math.Round(float64(ct[i].X) * s))
			ct[i].Y = int32(math.Round(float64(ct[i].Y) * s))
		}
	}
	return cs
}

// encodeSimpleGlyph 把轮廓编码成 glyf 记录（不含指令、带 4 字节对齐）。
// 空轮廓返回 nil（loca 中长度为零）。返回的 bbox 用于 head/hhea 统计。
func encodeSimpleGlyph(cs Contours) (rec []byte, xMin, yMin, xMax, yMax int16, err error) {
	// 去掉零长度轮廓。
	valid := cs[:0]
	for _, ct := range cs {
		if len(ct) > 0 {
			valid = append(valid, ct)
		}
	}
	cs = valid
	if len(cs) == 0 {
		return nil, 0, 0, 0, 0, nil
	}
	if len(cs) > 32767 {
		return nil, 0, 0, 0, 0, errors.New("轮廓数量超过 TrueType 上限")
	}
	total := 0
	for _, ct := range cs {
		if len(ct) > 65535 {
			return nil, 0, 0, 0, 0, errors.New("轮廓点数超过上限")
		}
		total += len(ct)
	}
	if total > 65535 {
		return nil, 0, 0, 0, 0, errors.New("字形点数超过上限")
	}

	xMinV, yMinV := int32(math.MaxInt32), int32(math.MaxInt32)
	xMaxV, yMaxV := int32(math.MinInt32), int32(math.MinInt32)
	for _, ct := range cs {
		for _, p := range ct {
			if p.X < -32768 || p.X > 32767 || p.Y < -32768 || p.Y > 32767 {
				return nil, 0, 0, 0, 0, fmt.Errorf("字形坐标超出 int16 范围 (%d,%d)", p.X, p.Y)
			}
			xMinV = min(xMinV, p.X)
			xMaxV = max(xMaxV, p.X)
			yMinV = min(yMinV, p.Y)
			yMaxV = max(yMaxV, p.Y)
		}
	}

	var flags []byte
	var xData, yData []byte
	prevX, prevY := int32(0), int32(0)
	endPts := make([]int, len(cs))
	idx := 0
	for ci, ct := range cs {
		for _, p := range ct {
			fl := byte(0)
			if p.On {
				fl |= 0x01
			}
			dx, dy := p.X-prevX, p.Y-prevY
			if dx < -32768 || dx > 32767 || dy < -32768 || dy > 32767 {
				return nil, 0, 0, 0, 0, errors.New("相邻点相对坐标超出 int16 范围")
			}
			switch {
			case dx == 0:
				fl |= 0x10 // X_SHORT 未置位时，SAME 位表示增量为 0
			case dx >= -255 && dx <= 255:
				fl |= 0x02
				if dx > 0 {
					fl |= 0x10
				}
				xData = append(xData, byte(abs32(dx)))
			default:
				// 长坐标：SAME 位必须清零，否则解析方会把增量当作 0。
				xData = binary.BigEndian.AppendUint16(xData, uint16(int16(dx)))
			}
			switch {
			case dy == 0:
				fl |= 0x20
			case dy >= -255 && dy <= 255:
				fl |= 0x04
				if dy > 0 {
					fl |= 0x20
				}
				yData = append(yData, byte(abs32(dy)))
			default:
				yData = binary.BigEndian.AppendUint16(yData, uint16(int16(dy)))
			}
			flags = append(flags, fl)
			prevX, prevY = p.X, p.Y
			idx++
		}
		endPts[ci] = idx - 1
	}

	// 标志游程压缩。
	packed := make([]byte, 0, len(flags))
	for i := 0; i < len(flags); {
		fl := flags[i]
		j := i + 1
		for j < len(flags) && flags[j] == fl && j-i <= 256 {
			j++
		}
		if j-i > 1 {
			packed = append(packed, fl|0x08, byte(j-i-1))
		} else {
			packed = append(packed, fl)
		}
		i = j
	}

	rec = make([]byte, 0, 10+len(cs)*2+2+len(packed)+len(xData)+len(yData)+3)
	rec = binary.BigEndian.AppendUint16(rec, uint16(len(cs)))
	rec = binary.BigEndian.AppendUint16(rec, uint16(int16(xMinV)))
	rec = binary.BigEndian.AppendUint16(rec, uint16(int16(yMinV)))
	rec = binary.BigEndian.AppendUint16(rec, uint16(int16(xMaxV)))
	rec = binary.BigEndian.AppendUint16(rec, uint16(int16(yMaxV)))
	for _, e := range endPts {
		rec = binary.BigEndian.AppendUint16(rec, uint16(e))
	}
	rec = binary.BigEndian.AppendUint16(rec, 0) // instructionLength
	rec = append(rec, packed...)
	rec = append(rec, xData...)
	rec = append(rec, yData...)
	// loca 使用长格式，但把每条记录补齐到 4 字节，便于调试与对齐。
	for len(rec)%4 != 0 {
		rec = append(rec, 0)
	}
	return rec, int16(xMinV), int16(yMinV), int16(xMaxV), int16(yMaxV), nil
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}
