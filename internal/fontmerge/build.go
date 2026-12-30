package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"time"
)

// outTable 是待写入 sfnt 的一张表。
type outTable struct {
	tag  string
	data []byte
}

// buildSFNT 按规范组装字体：表目录按标签排序、表数据 4 字节对齐，
// 并计算每张表的校验和与 head.checkSumAdjustment。
func buildSFNT(tables []outTable) ([]byte, error) {
	if len(tables) == 0 {
		return nil, errors.New("没有可写出的表")
	}
	tables = append([]outTable(nil), tables...)
	sort.Slice(tables, func(i, j int) bool { return tables[i].tag < tables[j].tag })
	n := len(tables)
	if n > 4096 {
		return nil, errors.New("表数量过多")
	}
	for i := 1; i < n; i++ {
		if tables[i].tag == tables[i-1].tag {
			return nil, fmt.Errorf("重复的表 %q", tables[i].tag)
		}
	}
	dirEnd := 12 + n*16
	offset := align4(dirEnd)
	total := offset
	for _, t := range tables {
		total += align4(len(t.data))
	}
	out := make([]byte, total)
	version := uint32(0x00010000)
	for _, t := range tables {
		if t.tag == "CFF " || t.tag == "CFF2" {
			version = 0x4F54544F // OTTO
			break
		}
	}
	binary.BigEndian.PutUint32(out[0:], version)
	binary.BigEndian.PutUint16(out[4:], uint16(n))
	pow := 1
	sel := 0
	for pow*2 <= n {
		pow *= 2
		sel++
	}
	binary.BigEndian.PutUint16(out[6:], uint16(pow*16))
	binary.BigEndian.PutUint16(out[8:], uint16(sel))
	binary.BigEndian.PutUint16(out[10:], uint16(n*16-pow*16))

	pos := offset
	for i, t := range tables {
		data := t.data
		if t.tag == "head" {
			if len(data) < 12 {
				return nil, errors.New("head 表不完整")
			}
			data = append([]byte(nil), data...)
			for j := 8; j < 12; j++ {
				data[j] = 0
			}
		}
		rec := 12 + i*16
		copy(out[rec:rec+4], t.tag)
		binary.BigEndian.PutUint32(out[rec+4:], checksum(data))
		binary.BigEndian.PutUint32(out[rec+8:], uint32(pos))
		binary.BigEndian.PutUint32(out[rec+12:], uint32(len(t.data)))
		copy(out[pos:pos+len(data)], data)
		pos += align4(len(data))
	}
	// 字体整体校验和必须在 checkSumAdjustment 为 0 时计算。
	var headOff int
	for i, t := range tables {
		if t.tag == "head" {
			headOff = int(binary.BigEndian.Uint32(out[12+i*16+8:]))
			break
		}
	}
	if headOff == 0 {
		return nil, errors.New("缺少 head 表")
	}
	adj := uint32(0xB1B0AFBA) - checksum(out)
	binary.BigEndian.PutUint32(out[headOff+8:], adj)
	return out, nil
}

func checksum(b []byte) uint32 {
	var sum uint32
	i := 0
	for ; i+4 <= len(b); i += 4 {
		sum += binary.BigEndian.Uint32(b[i:])
	}
	if i < len(b) {
		var tail [4]byte
		copy(tail[:], b[i:])
		sum += binary.BigEndian.Uint32(tail[:])
	}
	return sum
}

// macEpoch 把 Unix 时间转换为 1904 年起的秒数（head 表时间格式）。
func macEpoch(unix int64) int64 { return unix + 2082844800 }

// buildHead 复制基础字体的 head 表并更新合并后的值。indexLocFormat 在
// TrueType 输出时为 1（长 loca），CFF 输出时为 0。
func buildHead(base []byte, xMin, yMin, xMax, yMax int16, indexLocFormat uint16) ([]byte, error) {
	if len(base) < 54 {
		return nil, errors.New("head 表不完整")
	}
	out := append([]byte(nil), base...)
	for i := 8; i < 12; i++ {
		out[i] = 0 // checkSumAdjustment 由 buildSFNT 计算
	}
	binary.BigEndian.PutUint64(out[28:], uint64(macEpoch(time.Now().Unix())))
	binary.BigEndian.PutUint16(out[36:], uint16(xMin))
	binary.BigEndian.PutUint16(out[38:], uint16(yMin))
	binary.BigEndian.PutUint16(out[40:], uint16(xMax))
	binary.BigEndian.PutUint16(out[42:], uint16(yMax))
	binary.BigEndian.PutUint16(out[48:], 2) // fontDirectionHint：混合方向
	binary.BigEndian.PutUint16(out[50:], indexLocFormat)
	binary.BigEndian.PutUint16(out[52:], 0)
	return out, nil
}

// buildHhea 复制基础字体的 hhea 表并更新水平度量统计。
func buildHhea(base []byte, advanceMax uint16, minLSB, minRSB, xMaxExtent int16, nMetrics int) ([]byte, error) {
	if len(base) < 36 {
		return nil, errors.New("hhea 表不完整")
	}
	out := append([]byte(nil), base...)
	binary.BigEndian.PutUint16(out[10:], advanceMax)
	binary.BigEndian.PutUint16(out[12:], uint16(minLSB))
	binary.BigEndian.PutUint16(out[14:], uint16(minRSB))
	binary.BigEndian.PutUint16(out[16:], uint16(xMaxExtent))
	binary.BigEndian.PutUint16(out[34:], uint16(nMetrics))
	return out, nil
}

// buildMaxp 复制 maxp 并更新字形统计。CFF 字体的 maxp 只有 0.5 版（6
// 字节），输出 TrueType 时需要补成完整的 1.0 表。
func buildMaxp(base []byte, numGlyphs, maxPoints, maxContours int) ([]byte, error) {
	if len(base) < 6 {
		return nil, errors.New("maxp 表不完整")
	}
	var out []byte
	if len(base) >= 32 {
		out = append([]byte(nil), base...)
	} else {
		out = make([]byte, 32)
		binary.BigEndian.PutUint32(out[0:], 0x00010000)
		binary.BigEndian.PutUint16(out[12:], 1) // maxZones
	}
	binary.BigEndian.PutUint16(out[4:], uint16(numGlyphs))
	binary.BigEndian.PutUint16(out[6:], uint16(clampU16(maxPoints)))
	binary.BigEndian.PutUint16(out[8:], uint16(clampU16(maxContours)))
	return out, nil
}

// buildMaxpCFF 生成 CFF 字体使用的 maxp 0.5 表（只保留字形数）。
func buildMaxpCFF(numGlyphs int) []byte {
	out := make([]byte, 6)
	binary.BigEndian.PutUint32(out[0:], 0x00005000)
	binary.BigEndian.PutUint16(out[4:], uint16(numGlyphs))
	return out
}

// buildPost 输出 post 3.0：不再携带字形名，避免名称表与合并后的字形
// 编号不一致；斜体角度、下划线等字段沿用基础字体。
func buildPost(base []byte) []byte {
	out := make([]byte, 32)
	copy(out, base)
	binary.BigEndian.PutUint32(out[0:], 0x00030000)
	for i := 16; i < 32; i++ {
		out[i] = 0
	}
	return out
}

// os2Range 是 OS/2 ulUnicodeRange 的一个覆盖区间。
type os2Range struct {
	bit    int
	lo, hi rune
}

var os2Ranges = []os2Range{
	{0, 0x0000, 0x007F}, {1, 0x0080, 0x00FF}, {2, 0x0100, 0x017F}, {3, 0x0180, 0x024F},
	{4, 0x0250, 0x02AF}, {5, 0x02B0, 0x02FF}, {6, 0x0300, 0x036F}, {7, 0x0370, 0x03FF},
	{8, 0x2C80, 0x2CFF}, {9, 0x0400, 0x04FF}, {10, 0x0530, 0x058F}, {11, 0x0590, 0x05FF},
	{13, 0x0600, 0x06FF}, {15, 0x0900, 0x097F}, {16, 0x0980, 0x09FF}, {17, 0x0A00, 0x0A7F},
	{18, 0x0A80, 0x0AFF}, {19, 0x0B00, 0x0B7F}, {20, 0x0B80, 0x0BFF}, {21, 0x0C00, 0x0C7F},
	{22, 0x0C80, 0x0CFF}, {23, 0x0D00, 0x0D7F}, {24, 0x0E00, 0x0E7F}, {25, 0x0E80, 0x0EFF},
	{26, 0x10A0, 0x10FF}, {28, 0x1100, 0x11FF}, {29, 0x1E00, 0x1EFF}, {30, 0x1F00, 0x1FFF},
	{31, 0x2000, 0x206F}, {32, 0x2070, 0x209F}, {33, 0x20A0, 0x20CF}, {34, 0x20D0, 0x20FF},
	{35, 0x2100, 0x214F}, {36, 0x2150, 0x218F}, {37, 0x2190, 0x21FF}, {38, 0x2200, 0x22FF},
	{39, 0x2300, 0x23FF}, {40, 0x2400, 0x243F}, {41, 0x2440, 0x245F}, {42, 0x2460, 0x24FF},
	{43, 0x2500, 0x257F}, {44, 0x2580, 0x259F}, {45, 0x25A0, 0x25FF}, {46, 0x2600, 0x26FF},
	{47, 0x2700, 0x27BF}, {48, 0x3000, 0x303F}, {49, 0x3040, 0x309F}, {50, 0x30A0, 0x30FF},
	{51, 0x3100, 0x312F}, {52, 0x3130, 0x318F}, {53, 0xA840, 0xA87F}, {54, 0x3200, 0x32FF},
	{55, 0x3300, 0x33FF}, {56, 0xAC00, 0xD7AF}, {59, 0x3400, 0x4DBF}, {59, 0x4E00, 0x9FFF},
	{59, 0xF900, 0xFAFF}, {60, 0xE000, 0xF8FF}, {61, 0x31C0, 0x31EF},
	{62, 0xFB00, 0xFB4F}, {63, 0xFB50, 0xFDFF}, {64, 0xFE20, 0xFE2F}, {65, 0xFE10, 0xFE1F},
	{66, 0xFE50, 0xFE6F}, {67, 0xFE70, 0xFEFF}, {68, 0xFF00, 0xFFEF}, {69, 0xFFF0, 0xFFFF},
	{70, 0x0F00, 0x0FFF}, {71, 0x0700, 0x074F}, {72, 0x0780, 0x07BF}, {73, 0x0D80, 0x0DFF},
	{74, 0x1000, 0x109F}, {75, 0x1200, 0x137F}, {76, 0x13A0, 0x13FF}, {77, 0x1400, 0x167F},
	{78, 0x1680, 0x169F}, {79, 0x16A0, 0x16FF}, {80, 0x1780, 0x17FF}, {81, 0x1800, 0x18AF},
	{82, 0x2800, 0x28FF}, {83, 0xA000, 0xA48F}, {84, 0xA490, 0xA4CF}, {85, 0x1700, 0x171F},
	{86, 0x10300, 0x1032F}, {87, 0x10330, 0x1034F}, {88, 0x10400, 0x1044F},
	{90, 0x1D000, 0x1D24F}, {91, 0x1D400, 0x1D7FF}, {93, 0xFE00, 0xFE0F}, {94, 0xE0000, 0xE007F},
}

// buildOS2 复制 OS/2 并补充新增字符的 Unicode 范围、代码页与首末字符。
func buildOS2(base []byte, added []rune, first, last int, avgWidth int) []byte {
	if len(base) < 78 {
		return append([]byte(nil), base...)
	}
	out := append([]byte(nil), base...)
	var rangeBits [4]uint32
	for _, cp := range added {
		if cp > 0xFFFF {
			rangeBits[1] |= 1 << (57 - 32) // Non-Plane 0
			continue
		}
		for _, r := range os2Ranges {
			if cp >= r.lo && cp <= r.hi {
				rangeBits[r.bit/32] |= 1 << (r.bit % 32)
			}
		}
	}
	for i := 0; i < 4; i++ {
		off := 42 + i*4
		binary.BigEndian.PutUint32(out[off:], readU32(out, off)|rangeBits[i])
	}
	if len(out) >= 68 {
		binary.BigEndian.PutUint16(out[64:], uint16(clampU16(first)))
		binary.BigEndian.PutUint16(out[66:], uint16(clampU16(last)))
	}
	if len(out) >= 4 && avgWidth > 0 {
		binary.BigEndian.PutUint16(out[2:], uint16(clampU16(avgWidth)))
	}
	if len(out) >= 86 {
		var cpBits uint32
		for _, cp := range added {
			switch CategoryOf(cp) {
			case CatCJK:
				cpBits |= 1 << 18 // 936 GB2312
				cpBits |= 1 << 20 // 950 Big5
			case CatKana:
				cpBits |= 1 << 17 // 932 Shift-JIS
			case CatHangul:
				cpBits |= 1 << 19 // 949 Wansung
			case CatGreekCyr:
				if cp >= 0x0370 && cp <= 0x03FF || cp >= 0x1F00 && cp <= 0x1FFF {
					cpBits |= 1 << 3 // 1253 Greek
				}
				if cp >= 0x0400 && cp <= 0x052F {
					cpBits |= 1 << 2 // 1251 Cyrillic
				}
			}
		}
		binary.BigEndian.PutUint32(out[78:], readU32(out, 78)|cpBits)
	}
	return out
}

func clampU16(v int) int {
	if v < 0 {
		return 0
	}
	if v > 0xFFFF {
		return 0xFFFF
	}
	return v
}
