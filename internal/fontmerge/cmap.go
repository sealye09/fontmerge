package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

// Cmap 是 Unicode 码位到字形编号的映射。
type Cmap map[rune]uint16

// parseCmap 读取字体中可用的 Unicode cmap 子表，合并成一张映射。
// format 12 优先，format 4 补齐。
func (f *Font) parseCmap() (Cmap, error) {
	b := f.Table("cmap")
	if len(b) < 4 {
		return nil, errors.New("cmap 表缺失或不完整")
	}
	num := int(binary.BigEndian.Uint16(b[2:]))
	if 4+num*8 > len(b) {
		return nil, errors.New("cmap 记录被截断")
	}
	type sub struct {
		off    uint32
		format uint16
		rank   int
	}
	var subs []sub
	seen := map[uint32]bool{}
	for i := 0; i < num; i++ {
		rec := 4 + i*8
		platform := binary.BigEndian.Uint16(b[rec:])
		encoding := binary.BigEndian.Uint16(b[rec+2:])
		off := binary.BigEndian.Uint32(b[rec+4:])
		if int64(off)+2 > int64(len(b)) || seen[off] {
			continue
		}
		format := binary.BigEndian.Uint16(b[off:])
		rank := -1
		switch {
		case platform == 3 && encoding == 10 && format == 12:
			rank = 0
		case platform == 0 && (encoding == 4 || encoding == 6) && format == 12:
			rank = 1
		case platform == 3 && encoding == 1 && (format == 4 || format == 12):
			rank = 2
		case platform == 0 && format == 4:
			rank = 3
		case platform == 0 && (format == 0 || format == 6):
			rank = 4
		}
		if rank >= 0 {
			seen[off] = true
			subs = append(subs, sub{off, format, rank})
		}
	}
	if len(subs) == 0 {
		return nil, errors.New("字体没有可用的 Unicode cmap 子表")
	}
	sort.SliceStable(subs, func(i, j int) bool { return subs[i].rank < subs[j].rank })
	out := make(Cmap)
	for _, s := range subs {
		m, err := parseCmapSubtable(b[s.off:], s.format)
		if err != nil {
			continue // 损坏的子表跳过，其余子表仍可用
		}
		for cp, gid := range m {
			if gid == 0 {
				continue
			}
			if _, ok := out[cp]; !ok {
				out[cp] = gid
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("字体 cmap 没有有效映射")
	}
	return out, nil
}

func parseCmapSubtable(b []byte, format uint16) (Cmap, error) {
	switch format {
	case 0:
		return parseCmap0(b)
	case 4:
		return parseCmap4(b)
	case 6:
		return parseCmap6(b)
	case 12:
		return parseCmap12(b)
	default:
		return nil, fmt.Errorf("不支持的 cmap format %d", format)
	}
}

func parseCmap0(b []byte) (Cmap, error) {
	if len(b) < 6+256 {
		return nil, errors.New("cmap format 0 被截断")
	}
	m := make(Cmap)
	for cp := 0; cp < 256; cp++ {
		if gid := binary.BigEndian.Uint16(b[6+cp*2:]); gid != 0 {
			m[rune(cp)] = gid
		}
	}
	return m, nil
}

func parseCmap4(b []byte) (Cmap, error) {
	if len(b) < 14 {
		return nil, errors.New("cmap format 4 被截断")
	}
	segCount := int(binary.BigEndian.Uint16(b[6:])) / 2
	if segCount <= 0 || 16+8*segCount > len(b) {
		return nil, errors.New("cmap format 4 分段数量异常")
	}
	endBase := 14
	startBase := endBase + segCount*2 + 2
	deltaBase := startBase + segCount*2
	rangeBase := deltaBase + segCount*2
	m := make(Cmap)
	for i := 0; i < segCount; i++ {
		end := binary.BigEndian.Uint16(b[endBase+i*2:])
		start := binary.BigEndian.Uint16(b[startBase+i*2:])
		delta := binary.BigEndian.Uint16(b[deltaBase+i*2:])
		rangeOff := binary.BigEndian.Uint16(b[rangeBase+i*2:])
		if start > end {
			continue
		}
		for cp := uint32(start); cp <= uint32(end); cp++ {
			if cp == 0xFFFF {
				break
			}
			var gid uint16
			if rangeOff == 0 {
				gid = uint16((cp + uint32(delta)) & 0xFFFF)
			} else {
				addr := rangeBase + i*2 + int(rangeOff) + int(cp-uint32(start))*2
				if addr+2 > len(b) {
					continue
				}
				gid = binary.BigEndian.Uint16(b[addr:])
				if gid != 0 {
					gid = uint16((uint32(gid) + uint32(delta)) & 0xFFFF)
				}
			}
			if gid != 0 {
				m[rune(cp)] = gid
			}
		}
	}
	return m, nil
}

func parseCmap6(b []byte) (Cmap, error) {
	if len(b) < 10 {
		return nil, errors.New("cmap format 6 被截断")
	}
	first := int(binary.BigEndian.Uint16(b[6:]))
	count := int(binary.BigEndian.Uint16(b[8:]))
	if 10+count*2 > len(b) {
		return nil, errors.New("cmap format 6 被截断")
	}
	m := make(Cmap)
	for i := 0; i < count; i++ {
		gid := binary.BigEndian.Uint16(b[10+i*2:])
		if gid != 0 {
			m[rune(first+i)] = gid
		}
	}
	return m, nil
}

func parseCmap12(b []byte) (Cmap, error) {
	if len(b) < 16 {
		return nil, errors.New("cmap format 12 被截断")
	}
	n := int(binary.BigEndian.Uint32(b[12:]))
	if n < 0 || 16+n*12 > len(b) {
		return nil, errors.New("cmap format 12 组数量异常")
	}
	m := make(Cmap)
	for i := 0; i < n; i++ {
		base := 16 + i*12
		start := rune(binary.BigEndian.Uint32(b[base:]))
		end := rune(binary.BigEndian.Uint32(b[base+4:]))
		gid := binary.BigEndian.Uint32(b[base+8:])
		if start > end || start < 0 || end > 0x10FFFF {
			continue
		}
		for cp := start; cp <= end; cp++ {
			g := gid + uint32(cp-start)
			if g > 0xFFFF {
				break
			}
			if g != 0 {
				m[cp] = uint16(g)
			}
		}
	}
	return m, nil
}

// buildCmap 生成 cmap 表：format 4（BMP，兼容旧程序）与 format 12（全
// Unicode）。format 4 超出 64KB 时省略，仅保留 format 12。
func buildCmap(cmap Cmap) []byte {
	// 只保留有效码位。
	clean := make(Cmap, len(cmap))
	for cp, gid := range cmap {
		if gid == 0 || !validCodepoint(cp) {
			continue
		}
		clean[cp] = gid
	}
	cmap12 := buildCmap12(clean)
	cmap4, ok4 := buildCmap4(clean)

	// 手工构造，保证 format 4 的两条记录和 format 12 的两条记录共享子表。
	var subs [][]byte
	subIndex := map[string]int{}
	subOffsets := map[int]uint32{}
	idxFor := func(key string, data []byte) int {
		if i, ok := subIndex[key]; ok {
			return i
		}
		i := len(subs)
		subs = append(subs, data)
		subIndex[key] = i
		return i
	}
	var encRecs [][2]uint16
	var encSubs []int
	if ok4 {
		i := idxFor("f4", cmap4)
		encRecs = append(encRecs, [2]uint16{0, 3}, [2]uint16{3, 1})
		encSubs = append(encSubs, i, i)
	}
	i12 := idxFor("f12", cmap12)
	encRecs = append(encRecs, [2]uint16{0, 4}, [2]uint16{3, 10})
	encSubs = append(encSubs, i12, i12)

	n := len(encRecs)
	head := 4 + n*8
	pos := align4(head)
	for i, data := range subs {
		subOffsets[i] = uint32(pos)
		pos += align4(len(data))
	}
	out := make([]byte, pos)
	binary.BigEndian.PutUint16(out[0:], 0)
	binary.BigEndian.PutUint16(out[2:], uint16(n))
	for i, r := range encRecs {
		b := 4 + i*8
		binary.BigEndian.PutUint16(out[b:], r[0])
		binary.BigEndian.PutUint16(out[b+2:], r[1])
		binary.BigEndian.PutUint32(out[b+4:], subOffsets[encSubs[i]])
	}
	for i, data := range subs {
		copy(out[subOffsets[i]:], data)
	}
	return out
}

type cmapPair struct {
	cp  uint32
	gid uint16
}

func sortedPairs(cmap Cmap) []cmapPair {
	pairs := make([]cmapPair, 0, len(cmap))
	for cp, gid := range cmap {
		if cp < 0 || cp > 0x10FFFF || gid == 0 {
			continue
		}
		pairs = append(pairs, cmapPair{uint32(cp), gid})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].cp < pairs[j].cp })
	return pairs
}

func buildCmap12(cmap Cmap) []byte {
	pairs := sortedPairs(cmap)
	var groups [][3]uint32 // start, end, startGlyph
	for _, p := range pairs {
		n := len(groups)
		if n > 0 && groups[n-1][1]+1 == p.cp && groups[n-1][2]+(p.cp-groups[n-1][0]) == uint32(p.gid) {
			groups[n-1][1] = p.cp
			continue
		}
		groups = append(groups, [3]uint32{p.cp, p.cp, uint32(p.gid)})
	}
	out := make([]byte, 16+len(groups)*12)
	binary.BigEndian.PutUint16(out[0:], 12)
	binary.BigEndian.PutUint32(out[4:], uint32(len(out)))
	binary.BigEndian.PutUint32(out[12:], uint32(len(groups)))
	for i, g := range groups {
		b := 16 + i*12
		binary.BigEndian.PutUint32(out[b:], g[0])
		binary.BigEndian.PutUint32(out[b+4:], g[1])
		binary.BigEndian.PutUint32(out[b+8:], g[2])
	}
	return out
}

// cmap4Segment 是 format 4 的一个分段；glyphs 非空时用 idRangeOffset。
type cmap4Segment struct {
	start, end uint16
	delta      uint16
	glyphs     []uint16 // 覆盖 [start,end]，未映射为 0
}

func buildCmap4(cmap Cmap) ([]byte, bool) {
	pairs := sortedPairs(cmap)
	// 只保留 BMP，且排除 0xFFFF（保留给结束分段）。
	bmp := pairs[:0]
	for _, p := range pairs {
		if p.cp < 0xFFFF {
			bmp = append(bmp, p)
		}
	}
	if len(bmp) == 0 {
		return nil, false
	}

	// 先按「码位连续且 gid 同步递增」切成 delta 游程，再把相邻游程合并成
	// 字形数组分段，取两种编码中更省空间的一种。
	type run struct {
		start, end uint32
		delta      int64
	}
	var runs []run
	for _, p := range bmp {
		n := len(runs)
		if n > 0 {
			r := &runs[n-1]
			if r.end+1 == p.cp && int64(p.gid)-int64(p.cp) == r.delta {
				r.end = p.cp
				continue
			}
		}
		runs = append(runs, run{start: p.cp, end: p.cp, delta: int64(p.gid) - int64(p.cp)})
	}

	var segs []cmap4Segment
	const gapLimit = 4 // 合并时允许跨过的未映射码位（数组里填 0）
	for i := 0; i < len(runs); {
		// 先收集一个候选组。
		j := i + 1
		spanStart, spanEnd := runs[i].start, runs[i].end
		for j < len(runs) && runs[j].start <= spanEnd+gapLimit+1 {
			spanEnd = runs[j].end
			j++
		}
		deltaCost := (j - i) * 8
		arrayCost := 8 + int(spanEnd-spanStart+1)*2
		if arrayCost < deltaCost {
			glyphs := make([]uint16, spanEnd-spanStart+1)
			for k := i; k < j; k++ {
				for cp := runs[k].start; cp <= runs[k].end; cp++ {
					gid, _ := cmap[rune(cp)]
					glyphs[cp-spanStart] = gid
				}
			}
			segs = append(segs, cmap4Segment{start: uint16(spanStart), end: uint16(spanEnd), glyphs: glyphs})
		} else {
			for k := i; k < j; k++ {
				r := runs[k]
				segs = append(segs, cmap4Segment{
					start: uint16(r.start), end: uint16(r.end),
					delta: uint16(r.delta),
				})
			}
		}
		i = j
	}

	segCount := len(segs) + 1 // 末尾 0xFFFF 结束段
	length := 16 + segCount*8
	if length > 0xFFFF {
		return nil, false
	}
	out := make([]byte, length)
	binary.BigEndian.PutUint16(out[0:], 4)
	binary.BigEndian.PutUint16(out[2:], uint16(length))
	// 规范：searchRange = 2 * 2^floor(log2(segCount))。
	pow := 1
	sel := 0
	for pow*2 <= segCount {
		pow *= 2
		sel++
	}
	searchRange := 2 * pow
	binary.BigEndian.PutUint16(out[6:], uint16(segCount*2))
	binary.BigEndian.PutUint16(out[8:], uint16(searchRange))
	binary.BigEndian.PutUint16(out[10:], uint16(sel))
	binary.BigEndian.PutUint16(out[12:], uint16(segCount*2-searchRange))

	endBase := 14
	startBase := endBase + segCount*2 + 2
	deltaBase := startBase + segCount*2
	rangeBase := deltaBase + segCount*2
	var glyphArray []uint16
	for i, s := range segs {
		binary.BigEndian.PutUint16(out[endBase+i*2:], s.end)
		binary.BigEndian.PutUint16(out[startBase+i*2:], s.start)
		if s.glyphs == nil {
			binary.BigEndian.PutUint16(out[deltaBase+i*2:], s.delta)
			continue
		}
		offset := len(glyphArray)
		glyphArray = append(glyphArray, s.glyphs...)
		// idRangeOffset 从当前项到字形数组首项的字节距离。
		ro := (segCount-i)*2 + offset*2
		if ro > 0xFFFF {
			return nil, false
		}
		binary.BigEndian.PutUint16(out[rangeBase+i*2:], uint16(ro))
	}
	// 结束分段。
	last := segCount - 1
	binary.BigEndian.PutUint16(out[endBase+last*2:], 0xFFFF)
	binary.BigEndian.PutUint16(out[startBase+last*2:], 0xFFFF)
	binary.BigEndian.PutUint16(out[deltaBase+last*2:], 1)
	if len(glyphArray) > 0 {
		for _, g := range glyphArray {
			out = binary.BigEndian.AppendUint16(out, g)
		}
		if len(out) > 0xFFFF {
			return nil, false
		}
		binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
	}
	return out, true
}

func align4(n int) int { return (n + 3) &^ 3 }
