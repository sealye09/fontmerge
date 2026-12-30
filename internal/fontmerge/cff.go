package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// cffFont 是 CFF（CFF1）轮廓表的解析结果。只保留把字形转成轮廓所需的
// 数据：CharStrings INDEX、全局子程序，以及每个 FD 的局部子程序。
type cffFont struct {
	charStrings [][]byte
	globalSubrs [][]byte
	localSubrs  [][][]byte // 每个 FD 的局部子程序；非 CID 字体只有一项
	fdSelect    []int      // 每个字形对应的 FD；空表示只有 FD 0
	scaleX      float64    // FontMatrix 换算到字体单位后的缩放
	scaleY      float64
}

// cffReader 按字形编号返回 CFF 轮廓。
type cffReader struct {
	cff *cffFont
}

// newCFFReader 解析字体的 CFF 表。CFF2 由调用方先行拒绝。
func newCFFReader(f *Font) (*cffReader, error) {
	if f.Has("CFF2") {
		return nil, errors.New("暂不支持 CFF2 轮廓（可变字体）")
	}
	cff, err := f.cffTable()
	if err != nil {
		return nil, err
	}
	return &cffReader{cff: cff}, nil
}

func (r *cffReader) contours(gid int) (Contours, error) {
	cf := r.cff
	if gid < 0 || gid >= len(cf.charStrings) {
		return nil, fmt.Errorf("CFF 字形编号越界: %d", gid)
	}
	ctx := &cffCtx{
		gsubrs: cf.globalSubrs,
		lsubrs: cf.localSubrsFor(gid),
		scaleX: cf.scaleX,
		scaleY: cf.scaleY,
	}
	if err := ctx.exec(cf.charStrings[gid], 0); err != nil {
		return nil, fmt.Errorf("CFF 字形 %d: %w", gid, err)
	}
	ctx.closeContour()
	return ctx.contours, nil
}

func (cf *cffFont) localSubrsFor(gid int) [][]byte {
	if len(cf.localSubrs) == 0 {
		return nil
	}
	fd := 0
	if gid < len(cf.fdSelect) {
		fd = cf.fdSelect[gid]
	}
	if fd < 0 || fd >= len(cf.localSubrs) {
		fd = 0
	}
	return cf.localSubrs[fd]
}

// cffTable 解析并缓存 CFF 表，避免反复 Inspect 时重复解析大型 INDEX。
func (f *Font) cffTable() (*cffFont, error) {
	f.cffOnce.Do(func() {
		data := f.Table("CFF ")
		if len(data) == 0 {
			f.cffErr = errors.New("CFF 表缺失")
			return
		}
		upem := 1000
		if h, err := f.head(); err == nil && h.unitsPerEm > 0 {
			upem = int(h.unitsPerEm)
		}
		f.cff, f.cffErr = parseCFF(data, upem)
		if f.cffErr != nil {
			f.cffErr = fmt.Errorf("CFF 解析失败: %w", f.cffErr)
		}
	})
	return f.cff, f.cffErr
}

// parseCFF 解析 CFF1 表结构。
func parseCFF(data []byte, upem int) (*cffFont, error) {
	if len(data) < 4 {
		return nil, errors.New("CFF 头部被截断")
	}
	if data[0] != 1 {
		return nil, fmt.Errorf("不支持的 CFF 版本 %d.%d", data[0], data[1])
	}
	hdrSize := int(data[2])
	if hdrSize < 4 || hdrSize > len(data) {
		return nil, errors.New("CFF 头部长度异常")
	}
	// Name INDEX。
	if _, next, err := readCFFIndex(data, hdrSize); err != nil {
		return nil, fmt.Errorf("Name INDEX: %w", err)
	} else if next > len(data) {
		return nil, errors.New("Name INDEX 越界")
	} else {
		// Top DICT INDEX。
		topDicts, next2, err := readCFFIndex(data, next)
		if err != nil {
			return nil, fmt.Errorf("Top DICT INDEX: %w", err)
		}
		if len(topDicts) == 0 {
			return nil, errors.New("缺少 Top DICT")
		}
		top, err := parseCFFDict(topDicts[0])
		if err != nil {
			return nil, fmt.Errorf("Top DICT: %w", err)
		}
		// String INDEX。
		_, next3, err := readCFFIndex(data, next2)
		if err != nil {
			return nil, fmt.Errorf("String INDEX: %w", err)
		}
		// Global Subr INDEX。
		gsubrs, _, err := readCFFIndex(data, next3)
		if err != nil {
			return nil, fmt.Errorf("Global Subr INDEX: %w", err)
		}
		csOff := dictInt(top, 17) // CharStrings
		if csOff <= 0 || csOff > len(data) {
			return nil, errors.New("Top DICT 缺少有效的 CharStrings 偏移")
		}
		charStrings, _, err := readCFFIndex(data, csOff)
		if err != nil {
			return nil, fmt.Errorf("CharStrings INDEX: %w", err)
		}
		if len(charStrings) == 0 {
			return nil, errors.New("CFF 没有字形")
		}
		cff := &cffFont{
			charStrings: charStrings,
			globalSubrs: gsubrs,
			scaleX:      1,
			scaleY:      1,
		}
		if matrix := top[0x0c07]; len(matrix) >= 6 && matrix[0] != 0 && matrix[3] != 0 && upem > 0 {
			cff.scaleX = matrix[0] * float64(upem)
			cff.scaleY = matrix[3] * float64(upem)
		}
		// 非 CID 字体：Top DICT 的 Private 作用于全部字形。
		singleSubrs := parsePrivateSubrs(data, top[18])
		// CID 字体：FDArray / FDSelect。
		if fdArrayOff := dictInt(top, 0x0c24); fdArrayOff > 0 {
			fdDicts, _, err := readCFFIndex(data, fdArrayOff)
			if err != nil {
				return nil, fmt.Errorf("FDArray: %w", err)
			}
			cff.localSubrs = make([][][]byte, len(fdDicts))
			for i, fdData := range fdDicts {
				fd, err := parseCFFDict(fdData)
				if err != nil {
					return nil, fmt.Errorf("Font DICT %d: %w", i, err)
				}
				cff.localSubrs[i] = parsePrivateSubrs(data, fd[18])
				// CID 字体的 FontMatrix 位于 Font DICT；第一个 FD 的缩放
				// 适用于默认字形。
				if i == 0 {
					if m := fd[0x0c07]; len(m) >= 6 && m[0] != 0 && m[3] != 0 && upem > 0 {
						cff.scaleX = m[0] * float64(upem)
						cff.scaleY = m[3] * float64(upem)
					}
				}
			}
			fdSelectOff := dictInt(top, 0x0c25)
			if fdSelectOff > 0 {
				cff.fdSelect, err = parseFDSelect(data, fdSelectOff, len(charStrings))
				if err != nil {
					return nil, fmt.Errorf("FDSelect: %w", err)
				}
			}
		} else {
			cff.localSubrs = [][][]byte{singleSubrs}
		}
		return cff, nil
	}
}

// parsePrivateSubrs 读取 Private DICT 中的 Subrs。operands 为 Top DICT
// 或 Font DICT 的 Private 操作数 [size, offset]。
func parsePrivateSubrs(data []byte, operands []float64) [][]byte {
	if len(operands) < 2 {
		return nil
	}
	size, off := int(operands[0]), int(operands[1])
	if size <= 0 || off <= 0 || off+size > len(data) {
		return nil
	}
	priv, err := parseCFFDict(data[off : off+size])
	if err != nil {
		return nil
	}
	subrsOff := dictInt(priv, 19)
	if subrsOff <= 0 {
		return nil
	}
	// Subrs 偏移相对 Private DICT 起点。
	subrs, _, err := readCFFIndex(data, off+subrsOff)
	if err != nil {
		return nil
	}
	return subrs
}

// readCFFIndex 读取一个 CFF INDEX，返回各项与下一段的偏移。
func readCFFIndex(b []byte, off int) ([][]byte, int, error) {
	if off < 0 || off+2 > len(b) {
		return nil, 0, errors.New("INDEX 越界")
	}
	count := int(binary.BigEndian.Uint16(b[off:]))
	if count == 0 {
		return nil, off + 2, nil
	}
	if off+3 > len(b) {
		return nil, 0, errors.New("INDEX 被截断")
	}
	offSize := int(b[off+2])
	if offSize < 1 || offSize > 4 {
		return nil, 0, fmt.Errorf("INDEX offSize 异常: %d", offSize)
	}
	offsetsStart := off + 3
	dataStart := offsetsStart + (count+1)*offSize
	if dataStart > len(b) {
		return nil, 0, errors.New("INDEX 偏移表被截断")
	}
	offsets := make([]uint32, count+1)
	for i := range offsets {
		offsets[i] = readCFFOffset(b, offsetsStart+i*offSize, offSize)
	}
	if offsets[0] != 1 {
		return nil, 0, errors.New("INDEX 首个偏移不是 1")
	}
	items := make([][]byte, count)
	for i := 0; i < count; i++ {
		start := int64(dataStart) + int64(offsets[i]) - 1
		end := int64(dataStart) + int64(offsets[i+1]) - 1
		if end < start || end > int64(len(b)) {
			return nil, 0, errors.New("INDEX 项越界")
		}
		items[i] = b[start:end]
	}
	next := int(int64(dataStart) + int64(offsets[count]) - 1)
	return items, next, nil
}

func readCFFOffset(b []byte, off, size int) uint32 {
	var v uint32
	for i := 0; i < size; i++ {
		v = v<<8 | uint32(b[off+i])
	}
	return v
}

// parseCFFDict 把 DICT 数据解析成「运算符 -> 操作数」。
func parseCFFDict(data []byte) (map[int][]float64, error) {
	out := make(map[int][]float64)
	var operands []float64
	for i := 0; i < len(data); {
		b0 := int(data[i])
		switch {
		case b0 <= 21:
			i++
			op := b0
			if b0 == 12 {
				if i >= len(data) {
					return nil, errors.New("DICT 转义运算符被截断")
				}
				op = 0x0c00 | int(data[i])
				i++
			}
			out[op] = append([]float64(nil), operands...)
			operands = operands[:0]
		case b0 == 28:
			if i+3 > len(data) {
				return nil, errors.New("DICT 短整数被截断")
			}
			operands = append(operands, float64(int16(binary.BigEndian.Uint16(data[i+1:]))))
			i += 3
		case b0 == 29:
			if i+5 > len(data) {
				return nil, errors.New("DICT 长整数被截断")
			}
			operands = append(operands, float64(int32(binary.BigEndian.Uint32(data[i+1:]))))
			i += 5
		case b0 == 30:
			v, next, err := readCFFReal(data, i+1)
			if err != nil {
				return nil, err
			}
			operands = append(operands, v)
			i = next
		case b0 >= 32 && b0 <= 246:
			operands = append(operands, float64(b0-139))
			i++
		case b0 >= 247 && b0 <= 250:
			if i+2 > len(data) {
				return nil, errors.New("DICT 数字被截断")
			}
			operands = append(operands, float64((b0-247)*256+int(data[i+1])+108))
			i += 2
		case b0 >= 251 && b0 <= 254:
			if i+2 > len(data) {
				return nil, errors.New("DICT 数字被截断")
			}
			operands = append(operands, float64(-(b0-251)*256-int(data[i+1])-108))
			i += 2
		default:
			return nil, fmt.Errorf("DICT 包含保留字节 %d", b0)
		}
	}
	return out, nil
}

func readCFFReal(b []byte, i int) (float64, int, error) {
	var sb strings.Builder
	for i < len(b) {
		by := b[i]
		i++
		for _, nib := range [2]int{int(by >> 4), int(by & 0x0F)} {
			switch nib {
			case 0xA:
				sb.WriteByte('.')
			case 0xB:
				sb.WriteByte('E')
			case 0xC:
				sb.WriteString("E-")
			case 0xD:
				return 0, i, errors.New("DICT 实数包含非法半字节")
			case 0xE:
				sb.WriteByte('-')
			case 0xF:
				v, err := strconv.ParseFloat(sb.String(), 64)
				if err != nil {
					return 0, i, fmt.Errorf("DICT 实数非法: %q", sb.String())
				}
				return v, i, nil
			default:
				sb.WriteByte(byte('0' + nib))
			}
		}
	}
	return 0, i, errors.New("DICT 实数被截断")
}

func dictInt(d map[int][]float64, op int) int {
	vals := d[op]
	if len(vals) == 0 {
		return 0
	}
	return int(vals[len(vals)-1])
}

// parseFDSelect 解析 CID 字体的 FDSelect 表。
func parseFDSelect(data []byte, off, numGlyphs int) ([]int, error) {
	if off < 0 || off >= len(data) {
		return nil, errors.New("FDSelect 越界")
	}
	out := make([]int, numGlyphs)
	switch data[off] {
	case 0:
		if off+1+numGlyphs > len(data) {
			return nil, errors.New("FDSelect format 0 被截断")
		}
		for i := 0; i < numGlyphs; i++ {
			out[i] = int(data[off+1+i])
		}
		return out, nil
	case 3:
		if off+3 > len(data) {
			return nil, errors.New("FDSelect format 3 被截断")
		}
		nRanges := int(binary.BigEndian.Uint16(data[off+1:]))
		p := off + 3
		if p+nRanges*3+2 > len(data) {
			return nil, errors.New("FDSelect format 3 范围被截断")
		}
		type fdRange struct{ first, fd int }
		ranges := make([]fdRange, 0, nRanges)
		for i := 0; i < nRanges; i++ {
			first := int(binary.BigEndian.Uint16(data[p:]))
			fd := int(data[p+2])
			ranges = append(ranges, fdRange{first, fd})
			p += 3
		}
		sentinel := int(binary.BigEndian.Uint16(data[p:]))
		for i := 0; i < numGlyphs; i++ {
			fd := 0
			for r := range ranges {
				end := sentinel
				if r+1 < len(ranges) {
					end = ranges[r+1].first
				}
				if i >= ranges[r].first && i < end {
					fd = ranges[r].fd
					break
				}
			}
			out[i] = fd
		}
		return out, nil
	default:
		return nil, fmt.Errorf("不支持的 FDSelect format %d", data[off])
	}
}

// cffPoint 是轮廓构建阶段的浮点坐标点。
type cffPoint struct {
	x, y float64
	on   bool
}

// cffCtx 是 Type 2 charstring 的解释器状态。
type cffCtx struct {
	gsubrs    [][]byte
	lsubrs    [][]byte
	stack     []float64
	transient [32]float64
	x, y      float64
	cur       []cffPoint
	contours  Contours
	stems     int
	haveWidth bool
	width     float64
	done      bool
	scaleX    float64
	scaleY    float64
}

const cffMaxOperands = 96

func (c *cffCtx) push(v float64) error {
	if len(c.stack) >= cffMaxOperands {
		return errors.New("CFF 操作数栈溢出")
	}
	c.stack = append(c.stack, v)
	return nil
}

// exec 执行一段 charstring。子程序共享操作数栈。
func (c *cffCtx) exec(prog []byte, depth int) error {
	if depth > 10 {
		return errors.New("CFF 子程序嵌套过深")
	}
	for i := 0; i < len(prog); {
		if c.done {
			return nil
		}
		b0 := int(prog[i])
		i++
		// 数字。
		switch {
		case b0 == 28:
			if i+2 > len(prog) {
				return errors.New("charstring 短整数被截断")
			}
			if err := c.push(float64(int16(binary.BigEndian.Uint16(prog[i:])))); err != nil {
				return err
			}
			i += 2
			continue
		case b0 == 255:
			if i+4 > len(prog) {
				return errors.New("charstring 定点数被截断")
			}
			if err := c.push(float64(int32(binary.BigEndian.Uint32(prog[i:]))) / 65536); err != nil {
				return err
			}
			i += 4
			continue
		case b0 >= 32 && b0 <= 246:
			if err := c.push(float64(b0 - 139)); err != nil {
				return err
			}
			continue
		case b0 >= 247 && b0 <= 250:
			if i >= len(prog) {
				return errors.New("charstring 数字被截断")
			}
			if err := c.push(float64((b0-247)*256 + int(prog[i]) + 108)); err != nil {
				return err
			}
			i++
			continue
		case b0 >= 251 && b0 <= 254:
			if i >= len(prog) {
				return errors.New("charstring 数字被截断")
			}
			if err := c.push(float64(-(b0-251)*256 - int(prog[i]) - 108)); err != nil {
				return err
			}
			i++
			continue
		}

		switch b0 {
		case 1, 3, 18, 23: // hstem / vstem / hstemhm / vstemhm
			c.takeWidthForStem()
			c.stems += len(c.stack) / 2
			c.stack = c.stack[:0]
		case 19, 20: // hintmask / cntrmask
			c.takeWidthForStem()
			c.stems += len(c.stack) / 2
			c.stack = c.stack[:0]
			maskLen := (c.stems + 7) / 8
			if i+maskLen > len(prog) {
				return errors.New("hintmask 被截断")
			}
			i += maskLen
		case 21: // rmoveto
			if !c.prepareMove(2) || len(c.stack) != 2 {
				return errors.New("rmoveto 参数数量错误")
			}
			c.moveTo(c.stack[0], c.stack[1])
			c.stack = c.stack[:0]
		case 22: // hmoveto
			if !c.prepareMove(1) || len(c.stack) != 1 {
				return errors.New("hmoveto 参数数量错误")
			}
			c.moveTo(c.stack[0], 0)
			c.stack = c.stack[:0]
		case 4: // vmoveto
			if !c.prepareMove(1) || len(c.stack) != 1 {
				return errors.New("vmoveto 参数数量错误")
			}
			c.moveTo(0, c.stack[0])
			c.stack = c.stack[:0]
		case 5: // rlineto
			if len(c.stack)%2 != 0 {
				return errors.New("rlineto 参数数量错误")
			}
			for j := 0; j < len(c.stack); j += 2 {
				c.lineTo(c.stack[j], c.stack[j+1])
			}
			c.stack = c.stack[:0]
		case 6: // hlineto
			for j := 0; j < len(c.stack); j++ {
				if j%2 == 0 {
					c.lineTo(c.stack[j], 0)
				} else {
					c.lineTo(0, c.stack[j])
				}
			}
			c.stack = c.stack[:0]
		case 7: // vlineto
			for j := 0; j < len(c.stack); j++ {
				if j%2 == 0 {
					c.lineTo(0, c.stack[j])
				} else {
					c.lineTo(c.stack[j], 0)
				}
			}
			c.stack = c.stack[:0]
		case 8: // rrcurveto
			if len(c.stack)%6 != 0 {
				return errors.New("rrcurveto 参数数量错误")
			}
			for j := 0; j < len(c.stack); j += 6 {
				c.curveRel(c.stack[j], c.stack[j+1], c.stack[j+2],
					c.stack[j+3], c.stack[j+4], c.stack[j+5])
			}
			c.stack = c.stack[:0]
		case 24: // rcurveline
			j := 0
			for len(c.stack)-j > 2 {
				if len(c.stack)-j < 6 {
					return errors.New("rcurveline 参数数量错误")
				}
				c.curveRel(c.stack[j], c.stack[j+1], c.stack[j+2],
					c.stack[j+3], c.stack[j+4], c.stack[j+5])
				j += 6
			}
			if len(c.stack)-j != 2 {
				return errors.New("rcurveline 参数数量错误")
			}
			c.lineTo(c.stack[j], c.stack[j+1])
			c.stack = c.stack[:0]
		case 25: // rlinecurve
			j := 0
			for len(c.stack)-j > 6 {
				if len(c.stack)-j < 2 {
					return errors.New("rlinecurve 参数数量错误")
				}
				c.lineTo(c.stack[j], c.stack[j+1])
				j += 2
			}
			if len(c.stack)-j != 6 {
				return errors.New("rlinecurve 参数数量错误")
			}
			c.curveRel(c.stack[j], c.stack[j+1], c.stack[j+2],
				c.stack[j+3], c.stack[j+4], c.stack[j+5])
			c.stack = c.stack[:0]
		case 26: // vvcurveto
			if err := c.vvCurves(); err != nil {
				return err
			}
			c.stack = c.stack[:0]
		case 27: // hhcurveto
			if err := c.hhCurves(); err != nil {
				return err
			}
			c.stack = c.stack[:0]
		case 30, 31: // vhcurveto / hvcurveto
			if err := c.vhHvCurves(b0 == 31); err != nil {
				return err
			}
			c.stack = c.stack[:0]
		case 10, 29: // callsubr / callgsubr
			n := len(c.stack)
			if n == 0 {
				return errors.New("callsubr 缺少子程序编号")
			}
			idx := int(c.stack[n-1])
			c.stack = c.stack[:n-1]
			subrs := c.lsubrs
			if b0 == 29 {
				subrs = c.gsubrs
			}
			j := idx + subrBias(len(subrs))
			if j < 0 || j >= len(subrs) {
				return fmt.Errorf("CFF 子程序编号越界: %d", idx)
			}
			if err := c.exec(subrs[j], depth+1); err != nil {
				return err
			}
		case 11: // return
			return nil
		case 14: // endchar
			c.closeContour()
			c.stack = c.stack[:0]
			c.done = true
			return nil
		case 12: // 转义运算符
			if i >= len(prog) {
				return errors.New("charstring 转义运算符被截断")
			}
			b1 := prog[i]
			i++
			if err := c.escape(b1); err != nil {
				return err
			}
		default:
			return fmt.Errorf("未知的 charstring 运算符 %d", b0)
		}
	}
	return nil
}

// takeWidthForStem 处理首个 stem 运算符前可能出现的宽度操作数。
func (c *cffCtx) takeWidthForStem() {
	if c.haveWidth {
		return
	}
	if len(c.stack)%2 == 1 {
		c.width = c.stack[0]
		c.stack = c.stack[1:]
	}
	c.haveWidth = true
}

// prepareMove 处理 moveto 前的宽度操作数，并检查参数数量。
func (c *cffCtx) prepareMove(expected int) bool {
	if !c.haveWidth {
		if len(c.stack) == expected+1 {
			c.width = c.stack[0]
			c.stack = c.stack[1:]
		}
		c.haveWidth = true
	}
	return len(c.stack) == expected
}

func (c *cffCtx) escape(b1 byte) error {
	switch b1 {
	case 34: // hflex
		if len(c.stack) != 7 {
			return errors.New("hflex 参数数量错误")
		}
		a := c.stack
		c.curveRel(a[0], 0, a[1], a[2], a[3], 0)
		c.curveRel(a[4], 0, a[5], -a[2], a[6], 0)
		c.stack = c.stack[:0]
	case 35: // flex
		if len(c.stack) != 13 {
			return errors.New("flex 参数数量错误")
		}
		a := c.stack
		c.curveRel(a[0], a[1], a[2], a[3], a[4], a[5])
		c.curveRel(a[6], a[7], a[8], a[9], a[10], a[11])
		c.stack = c.stack[:0]
	case 36: // hflex1
		if len(c.stack) != 9 {
			return errors.New("hflex1 参数数量错误")
		}
		a := c.stack
		c.curveRel(a[0], a[1], a[2], a[3], a[4], 0)
		c.curveRel(a[5], 0, a[6], a[7], a[8], 0)
		c.stack = c.stack[:0]
	case 37: // flex1
		if len(c.stack) != 11 {
			return errors.New("flex1 参数数量错误")
		}
		a := c.stack
		sumX := a[0] + a[2] + a[4] + a[6] + a[8]
		sumY := a[1] + a[3] + a[5] + a[7] + a[9]
		var dx6, dy6 float64
		if math.Abs(sumX) > math.Abs(sumY) {
			dx6, dy6 = a[10], -sumY
		} else {
			dx6, dy6 = -sumX, a[10]
		}
		c.curveRel(a[0], a[1], a[2], a[3], a[4], a[5])
		c.curveRel(a[6], a[7], a[8], a[9], dx6, dy6)
		c.stack = c.stack[:0]
	case 3, 4, 5, 9, 10, 11, 12, 14, 15, 18, 20, 21, 22, 23, 24, 26, 27, 28, 29, 30:
		return c.arithmetic(b1)
	case 16, 17: // callothersubr / pop（Type 1 兼容，少数老字体使用）
		c.stack = c.stack[:0]
	default:
		return fmt.Errorf("未知的 charstring 转义运算符 12 %d", b1)
	}
	return nil
}

// arithmetic 实现 Type 2 的算术、临时存储与栈操作。
func (c *cffCtx) arithmetic(op byte) error {
	pop := func() (float64, bool) {
		if len(c.stack) == 0 {
			return 0, false
		}
		v := c.stack[len(c.stack)-1]
		c.stack = c.stack[:len(c.stack)-1]
		return v, true
	}
	pushB := func(b bool) error {
		if b {
			return c.push(1)
		}
		return c.push(0)
	}
	switch op {
	case 3: // and
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("and 缺少操作数")
		}
		return pushB(a != 0 && b != 0)
	case 4: // or
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("or 缺少操作数")
		}
		return pushB(a != 0 || b != 0)
	case 5: // not
		a, ok := pop()
		if !ok {
			return errors.New("not 缺少操作数")
		}
		return pushB(a == 0)
	case 9: // abs
		a, ok := pop()
		if !ok {
			return errors.New("abs 缺少操作数")
		}
		return c.push(math.Abs(a))
	case 10: // add
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("add 缺少操作数")
		}
		return c.push(a + b)
	case 11: // sub
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("sub 缺少操作数")
		}
		return c.push(a - b)
	case 12: // div
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 || b == 0 {
			return errors.New("div 操作数非法")
		}
		return c.push(a / b)
	case 14: // neg
		a, ok := pop()
		if !ok {
			return errors.New("neg 缺少操作数")
		}
		return c.push(-a)
	case 15: // eq
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("eq 缺少操作数")
		}
		return pushB(a == b)
	case 18: // drop
		if _, ok := pop(); !ok {
			return errors.New("drop 缺少操作数")
		}
		return nil
	case 20: // put
		i, ok1 := pop()
		v, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("put 缺少操作数")
		}
		c.transient[int(i)&31] = v
		return nil
	case 21: // get
		i, ok := pop()
		if !ok {
			return errors.New("get 缺少操作数")
		}
		return c.push(c.transient[int(i)&31])
	case 22: // ifelse
		v2, ok1 := pop()
		v1, ok2 := pop()
		s2, ok3 := pop()
		s1, ok4 := pop()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return errors.New("ifelse 缺少操作数")
		}
		if v1 <= v2 {
			return c.push(s1)
		}
		return c.push(s2)
	case 23: // random
		return c.push(0.5)
	case 24: // mul
		b, ok1 := pop()
		a, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("mul 缺少操作数")
		}
		return c.push(a * b)
	case 26: // sqrt
		a, ok := pop()
		if !ok {
			return errors.New("sqrt 缺少操作数")
		}
		if a < 0 {
			a = 0
		}
		return c.push(math.Sqrt(a))
	case 27: // dup
		if len(c.stack) == 0 {
			return errors.New("dup 缺少操作数")
		}
		return c.push(c.stack[len(c.stack)-1])
	case 28: // exch
		n := len(c.stack)
		if n < 2 {
			return errors.New("exch 缺少操作数")
		}
		c.stack[n-1], c.stack[n-2] = c.stack[n-2], c.stack[n-1]
		return nil
	case 29: // index
		i, ok := pop()
		if !ok || int(i) < 0 || int(i) >= len(c.stack) {
			return errors.New("index 操作数非法")
		}
		return c.push(c.stack[len(c.stack)-1-int(i)])
	case 30: // roll
		n, ok1 := pop()
		j, ok2 := pop()
		if !ok1 || !ok2 {
			return errors.New("roll 缺少操作数")
		}
		count := int(n)
		if count <= 0 || count > len(c.stack) {
			return errors.New("roll 数量非法")
		}
		shift := ((int(j) % count) + count) % count
		if shift == 0 {
			return nil
		}
		seg := c.stack[len(c.stack)-count:]
		rot := make([]float64, count)
		for i := 0; i < count; i++ {
			rot[(i+shift)%count] = seg[i]
		}
		copy(seg, rot)
		return nil
	}
	return nil
}

func (c *cffCtx) vvCurves() error {
	n := len(c.stack)
	j := 0
	dx1 := 0.0
	if n%4 == 1 {
		dx1 = c.stack[0]
		j = 1
	}
	if (n-j)%4 != 0 {
		return errors.New("vvcurveto 参数数量错误")
	}
	for ; j+4 <= n; j += 4 {
		c.curveRel(dx1, c.stack[j], c.stack[j+1], c.stack[j+2], 0, c.stack[j+3])
		dx1 = 0
	}
	return nil
}

func (c *cffCtx) hhCurves() error {
	n := len(c.stack)
	j := 0
	dy1 := 0.0
	if n%4 == 1 {
		dy1 = c.stack[0]
		j = 1
	}
	if (n-j)%4 != 0 {
		return errors.New("hhcurveto 参数数量错误")
	}
	for ; j+4 <= n; j += 4 {
		c.curveRel(c.stack[j], dy1, c.stack[j+1], c.stack[j+2], c.stack[j+3], 0)
		dy1 = 0
	}
	return nil
}

// vhHvCurves 处理 hvcurveto（horizontal=true）与 vhcurveto。
func (c *cffCtx) vhHvCurves(horizontal bool) error {
	n := len(c.stack)
	j := 0
	for n-j >= 4 {
		var dx1, dy1, dx2, dy2, dx3, dy3 float64
		if horizontal {
			dx1, dx2, dy2, dy3 = c.stack[j], c.stack[j+1], c.stack[j+2], c.stack[j+3]
			j += 4
			if n-j == 1 {
				dx3 = c.stack[j]
				j++
			}
		} else {
			dy1, dx2, dy2, dx3 = c.stack[j], c.stack[j+1], c.stack[j+2], c.stack[j+3]
			j += 4
			if n-j == 1 {
				dy3 = c.stack[j]
				j++
			}
		}
		c.curveRel(dx1, dy1, dx2, dy2, dx3, dy3)
		horizontal = !horizontal
	}
	if j != n {
		return errors.New("hv/vhcurveto 参数数量错误")
	}
	return nil
}

func subrBias(n int) int {
	switch {
	case n < 1240:
		return 107
	case n < 33900:
		return 1131
	default:
		return 32768
	}
}

func (c *cffCtx) moveTo(dx, dy float64) {
	c.closeContour()
	c.x += dx
	c.y += dy
	c.cur = append(c.cur, cffPoint{x: c.x, y: c.y, on: true})
}

func (c *cffCtx) lineTo(dx, dy float64) {
	if len(c.cur) == 0 {
		c.cur = append(c.cur, cffPoint{x: c.x, y: c.y, on: true})
	}
	c.x += dx
	c.y += dy
	c.cur = append(c.cur, cffPoint{x: c.x, y: c.y, on: true})
}

// curveRel 追加一段相对坐标的三次贝塞尔曲线，并转换为二次曲线序列。
func (c *cffCtx) curveRel(dx1, dy1, dx2, dy2, dx3, dy3 float64) {
	if len(c.cur) == 0 {
		c.cur = append(c.cur, cffPoint{x: c.x, y: c.y, on: true})
	}
	p0 := cffPoint{x: c.x, y: c.y, on: true}
	p1 := cffPoint{x: p0.x + dx1, y: p0.y + dy1}
	p2 := cffPoint{x: p1.x + dx2, y: p1.y + dy2}
	p3 := cffPoint{x: p2.x + dx3, y: p2.y + dy3}
	c.appendCubic(p0, p1, p2, p3, 0)
	c.x, c.y = p3.x, p3.y
}

// appendCubic 用二次贝塞尔逼近三次曲线；误差过大时在中点递归拆分。
func (c *cffCtx) appendCubic(p0, p1, p2, p3 cffPoint, depth int) {
	qx := (3*(p1.x+p2.x) - p0.x - p3.x) / 4
	qy := (3*(p1.y+p2.y) - p0.y - p3.y) / 4
	if depth >= 6 || cffCubicError(p0, p1, p2, p3, qx, qy) <= 0.5 {
		c.cur = append(c.cur,
			cffPoint{x: qx, y: qy},
			cffPoint{x: p3.x, y: p3.y, on: true},
		)
		return
	}
	a0 := cffMid(p0, p1)
	a1 := cffMid(p1, p2)
	a2 := cffMid(p2, p3)
	b0 := cffMid(a0, a1)
	b1 := cffMid(a1, a2)
	m := cffMid(b0, b1)
	c.appendCubic(p0, a0, b0, m, depth+1)
	c.appendCubic(m, b1, a2, p3, depth+1)
}

func cffMid(a, b cffPoint) cffPoint {
	return cffPoint{x: (a.x + b.x) / 2, y: (a.y + b.y) / 2}
}

// cffCubicError 估计三次曲线与其二次逼近在 1/4、3/4 处的偏差。
func cffCubicError(p0, p1, p2, p3 cffPoint, qx, qy float64) float64 {
	worst := 0.0
	for _, t := range []float64{0.25, 0.75} {
		cx := cffCubicAt(p0.x, p1.x, p2.x, p3.x, t)
		cy := cffCubicAt(p0.y, p1.y, p2.y, p3.y, t)
		mt := 1 - t
		qX := mt*mt*p0.x + 2*mt*t*qx + t*t*p3.x
		qY := mt*mt*p0.y + 2*mt*t*qy + t*t*p3.y
		worst = math.Max(worst, math.Hypot(cx-qX, cy-qY))
	}
	return worst
}

func cffCubicAt(a, b, c, d, t float64) float64 {
	mt := 1 - t
	return mt*mt*mt*a + 3*mt*mt*t*b + 3*mt*t*t*c + t*t*t*d
}

// closeContour 结束当前轮廓：去掉重复的闭合点并换算到字体单位。
func (c *cffCtx) closeContour() {
	pts := c.cur
	c.cur = nil
	if len(pts) > 1 {
		first, last := pts[0], pts[len(pts)-1]
		if first.on && last.on && first.x == last.x && first.y == last.y {
			pts = pts[:len(pts)-1]
		}
	}
	if len(pts) < 2 {
		return
	}
	ct := make([]Point, len(pts))
	sx, sy := c.scaleX, c.scaleY
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	for i, p := range pts {
		ct[i] = Point{
			X:  int32(math.Round(p.x * sx)),
			Y:  int32(math.Round(p.y * sy)),
			On: p.on,
		}
	}
	c.contours = append(c.contours, ct)
}
