package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"unicode"
)

// Progress 是一次合并任务的阶段与进度（0-1）。
type Progress struct {
	Stage    string
	Fraction float64
}

// Options 是合并参数。
type Options struct {
	Base, Donor *Font
	Family      string
	Categories  map[Category]bool
	// BaseCategories 限制基础字体在输出中保留哪些分类；nil 表示全部保留。
	// 空格字形始终保留，保证输出仍可排版。被剔除的码位只从 cmap 移除，
	// 对应字形数据仍留在文件中。
	BaseCategories map[Category]bool
	// Override 指定由字体2覆盖同名码位的分类。未覆盖的码位仍以字体1
	// 为准；字体2缺少的码位保持字体1的映射。
	Override map[Category]bool
	// Format 指定输出轮廓格式；FormatAuto 跟随字体1（CFF→OTF，其余→TTF）。
	Format   OutputFormat
	Progress func(Progress)
}

// Result 是合并产物与统计。
type Result struct {
	Data           []byte
	Family         string
	Format         OutputFormat
	AddedGlyphs    int
	AddedChars     int
	SkippedEmpty   int
	CategoryCounts map[Category]int
	Warnings       []string
	Base           Info
	Donor          Info
}

type newGlyph struct {
	rec      []byte // TrueType glyf 记录
	cs       []byte // CFF charstring
	adv      uint16
	lsb      int16
	xMin     int16
	yMin     int16
	xMax     int16
	yMax     int16
	points   int
	contours int
}

// glyphBox 是基础字体字形的包围盒；ok=false 表示空字形。
type glyphBox struct {
	xMin, yMin, xMax, yMax int16
	ok                     bool
}

// Merge 把字体2的字形写入字体1，返回完整的 TTF 或 OTF。默认只用字体2
// 补齐字体1缺少的码位；Options.Override 可让指定分类的字体2字形覆盖同名
// 码位，Options.BaseCategories 可把基础字体的部分分类从 cmap 中拆出。
// 输出格式由 Options.Format 决定，默认跟随字体1的轮廓类型。
func Merge(opts Options) (*Result, error) {
	base, donor := opts.Base, opts.Donor
	if base == nil || donor == nil {
		return nil, errors.New("请先选择字体1和字体2")
	}
	format := opts.Format
	if format == FormatAuto {
		format = base.DefaultOutputFormat()
	}
	if format != FormatTrueType && format != FormatCFF {
		return nil, errors.New("未知的输出格式")
	}
	report := func(frac float64, stage string) {
		if opts.Progress != nil {
			opts.Progress(Progress{Stage: stage, Fraction: frac})
		}
	}
	report(0.02, "检查字体")
	bi, di := base.Inspect(), donor.Inspect()
	if !bi.Mergable {
		return nil, fmt.Errorf("字体1不可用：%s", bi.Problem)
	}
	if !di.Mergable {
		return nil, fmt.Errorf("字体2不可用：%s", di.Problem)
	}

	bh, err := base.head()
	if err != nil {
		return nil, err
	}
	hh, err := base.hhea()
	if err != nil {
		return nil, err
	}
	dh, err := donor.head()
	if err != nil {
		return nil, fmt.Errorf("字体2 head 表: %w", err)
	}
	if dh.unitsPerEm == 0 {
		return nil, errors.New("字体2每 em 单位数为 0")
	}
	scale := float64(bh.unitsPerEm) / float64(dh.unitsPerEm)

	report(0.08, "读取字符映射")
	baseMap, err := base.parseCmap()
	if err != nil {
		return nil, fmt.Errorf("字体1 cmap: %w", err)
	}
	donorMap, err := donor.parseCmap()
	if err != nil {
		return nil, fmt.Errorf("字体2 cmap: %w", err)
	}
	baseReader, err := newOutlineReader(base)
	if err != nil {
		return nil, fmt.Errorf("字体1轮廓: %w", err)
	}
	donorReader, err := newOutlineReader(donor)
	if err != nil {
		return nil, fmt.Errorf("字体2轮廓: %w", err)
	}
	baseAdv, baseLSB, err := base.metrics()
	if err != nil {
		return nil, err
	}
	// 只有原样复制 glyf 时才需要 loca；其余情况都按轮廓重新编码。
	var baseLoca []uint32
	if base.outline() == outlineTrueType && format == FormatTrueType {
		baseLoca, err = base.loca()
		if err != nil {
			return nil, err
		}
	}
	donorAdv, _, err := donor.metrics()
	if err != nil {
		return nil, fmt.Errorf("字体2 hmtx: %w", err)
	}
	reader := donorReader
	baseNum := len(baseAdv)
	if baseNum > 0xFFFF {
		return nil, errors.New("字体1字形数超过上限")
	}

	// 收集要补充的字符，按码位排序保证输出可复现。
	type cand struct {
		cp  rune
		gid uint16
	}
	var cands []cand
	for cp, gid := range donorMap {
		if gid == 0 || int(gid) >= len(donorAdv) {
			continue
		}
		cat := CategoryOf(cp)
		if cat == "" {
			continue
		}
		if opts.Categories != nil && !opts.Categories[cat] {
			continue
		}
		if bg, ok := baseMap[cp]; ok && bg != 0 &&
			keepBaseCodepoint(cp, opts.BaseCategories) && !opts.Override[cat] {
			continue
		}
		cands = append(cands, cand{cp, gid})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].cp < cands[j].cp })
	unique := make(map[uint16]bool, len(cands))
	for _, c := range cands {
		unique[c.gid] = true
	}
	if baseNum+len(unique) > 0xFFFF {
		return nil, fmt.Errorf("需要写入 %d 个字形，超过 TrueType 的 65535 上限；请调整字符模块",
			len(unique))
	}

	report(0.15, "写入字形")
	var newGlyphs []newGlyph
	newID := make(map[uint16]int, len(unique))
	skipped := make(map[uint16]bool)
	addedMap := make(Cmap, len(cands))
	categoryCounts := make(map[Category]int, len(CategoryList))
	var addedCPs []rune
	warnings := []string{}
	skippedEmpty := 0
	lastReport := 0
	for i, c := range cands {
		if i-lastReport >= 128 {
			lastReport = i
			frac := 0.15 + 0.65*float64(i)/float64(max(1, len(cands)))
			report(frac, "写入字形")
		}
		if gid, ok := newID[c.gid]; ok {
			addedMap[c.cp] = uint16(baseNum + gid)
			categoryCounts[CategoryOf(c.cp)]++
			addedCPs = append(addedCPs, c.cp)
			continue
		}
		if skipped[c.gid] {
			skippedEmpty++
			continue
		}
		contours, err := reader.contours(int(c.gid))
		if err != nil {
			skipped[c.gid] = true
			warnings = append(warnings, fmt.Sprintf("字形 %d 解析失败，相关字符已跳过: %v", c.gid, err))
			continue
		}
		totalPts := 0
		for _, ct := range contours {
			totalPts += len(ct)
		}
		if totalPts == 0 && !unicode.IsSpace(c.cp) {
			// 彩色字形（如 emoji）的 glyf 轮廓可能为空；合并后会变成
			// 不可见的空字，比缺字更难发现，直接跳过。
			skipped[c.gid] = true
			skippedEmpty++
			continue
		}
		contours = scaleContours(contours, scale)
		var rec, cs []byte
		xMin, yMin, xMax, yMax, hasBox := contoursBBox(contours)
		if format == FormatTrueType {
			rec, xMin, yMin, xMax, yMax, err = encodeSimpleGlyph(contours)
		} else {
			cs, err = encodeCFFGlyph(contours)
		}
		if err != nil {
			skipped[c.gid] = true
			warnings = append(warnings, fmt.Sprintf("字形 %d 编码失败，相关字符已跳过: %v", c.gid, err))
			continue
		}
		adv := int(math.Round(float64(donorAdv[c.gid]) * scale))
		if adv < 0 {
			adv = 0
		}
		if adv > 0xFFFF {
			adv = 0xFFFF
		}
		lsb := int16(0)
		if hasBox {
			lsb = xMin
		}
		id := len(newGlyphs)
		g := newGlyph{
			adv: uint16(adv), lsb: lsb,
			xMin: xMin, yMin: yMin, xMax: xMax, yMax: yMax,
			points: totalPts, contours: len(contours),
			rec: rec, cs: cs,
		}
		newGlyphs = append(newGlyphs, g)
		newID[c.gid] = id
		addedMap[c.cp] = uint16(baseNum + id)
		categoryCounts[CategoryOf(c.cp)]++
		addedCPs = append(addedCPs, c.cp)
	}

	report(0.82, "重建字体表")
	// TrueType→TrueType 时原样保留基础字形的 hinting；其余组合都按轮廓
	// 重新编码为目标格式。补充字形追加在后。
	totalGlyphs := baseNum + len(newGlyphs)
	var glyf []byte
	var loca []uint32
	var charStrings [][]byte
	if format == FormatTrueType {
		loca = make([]uint32, totalGlyphs+1)
		glyf = make([]byte, 0, 64*1024+len(addedMap)*512)
	} else {
		charStrings = make([][]byte, totalGlyphs)
	}
	baseBoxes := make([]glyphBox, baseNum)
	baseMaxPoints, baseMaxContours := 0, 0
	copyBase := base.outline() == outlineTrueType && format == FormatTrueType
	if copyBase {
		if mp := base.Table("maxp"); len(mp) >= 32 {
			baseMaxPoints = int(binary.BigEndian.Uint16(mp[6:]))
			baseMaxContours = int(binary.BigEndian.Uint16(mp[8:]))
		}
	}
	if copyBase {
		baseGlyf := base.Table("glyf")
		for gid := 0; gid < baseNum; gid++ {
			loca[gid] = uint32(len(glyf))
			start, end := int(baseLoca[gid]), int(baseLoca[gid+1])
			if end > start {
				glyf = appendAligned(glyf, baseGlyf[start:end])
				if xMin, yMin, xMax, yMax, ok := base.glyphBBox(baseLoca, gid); ok {
					baseBoxes[gid] = glyphBox{xMin, yMin, xMax, yMax, true}
				}
			}
		}
	} else {
		stage := "转换 CFF 轮廓"
		if format == FormatCFF && base.outline() == outlineTrueType {
			stage = "生成 CFF 轮廓"
		}
		for gid := 0; gid < baseNum; gid++ {
			if format == FormatTrueType {
				loca[gid] = uint32(len(glyf))
			}
			if gid%512 == 0 {
				report(0.82+0.1*float64(gid)/float64(max(1, baseNum)), stage)
			}
			contours, err := baseReader.contours(gid)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("字体1字形 %d 解析失败: %v", gid, err))
				if format == FormatCFF {
					charStrings[gid] = []byte{14}
				}
				continue
			}
			if format == FormatTrueType {
				rec, xMin, yMin, xMax, yMax, err := encodeSimpleGlyph(contours)
				if err != nil {
					warnings = append(warnings, fmt.Sprintf("字体1字形 %d 编码失败: %v", gid, err))
					continue
				}
				pts := 0
				for _, ct := range contours {
					pts += len(ct)
				}
				baseMaxPoints = max(baseMaxPoints, pts)
				baseMaxContours = max(baseMaxContours, len(contours))
				if rec != nil {
					glyf = appendAligned(glyf, rec)
					baseBoxes[gid] = glyphBox{xMin, yMin, xMax, yMax, true}
				}
				continue
			}
			cs, encErr := encodeCFFGlyph(contours)
			if encErr != nil {
				warnings = append(warnings, fmt.Sprintf("字体1字形 %d 编码失败: %v", gid, encErr))
				cs = []byte{14}
			}
			charStrings[gid] = cs
			if xMin, yMin, xMax, yMax, ok := contoursBBox(contours); ok {
				baseBoxes[gid] = glyphBox{xMin, yMin, xMax, yMax, true}
			}
		}
		switch {
		case base.outline() == outlineCFF && format == FormatTrueType:
			warnings = append(warnings, "字体1为 CFF 轮廓，输出已转换为 TrueType；原字形的 hinting 会丢失。")
		case base.outline() == outlineTrueType && format == FormatCFF:
			warnings = append(warnings, "输出为 CFF（OTF），字体1的 TrueType hinting 会丢失。")
		default:
			warnings = append(warnings, "字体1的 CFF 轮廓已重新编码，原字形的 hinting 会丢失。")
		}
	}
	for i, g := range newGlyphs {
		if format == FormatTrueType {
			loca[baseNum+i] = uint32(len(glyf))
			glyf = append(glyf, g.rec...)
		} else {
			charStrings[baseNum+i] = g.cs
		}
	}
	if format == FormatTrueType {
		loca[totalGlyphs] = uint32(len(glyf))
	}

	// hmtx：基础字形补齐为每字形一项，再追加补充字形。
	advs := make([]uint16, baseNum+len(newGlyphs))
	lsbs := make([]int16, baseNum+len(newGlyphs))
	copy(advs, baseAdv)
	copy(lsbs, baseLSB)
	for i, g := range newGlyphs {
		advs[baseNum+i] = g.adv
		lsbs[baseNum+i] = g.lsb
	}
	hmtx := make([]byte, totalGlyphs*4)
	for i := 0; i < totalGlyphs; i++ {
		binary.BigEndian.PutUint16(hmtx[i*4:], advs[i])
		binary.BigEndian.PutUint16(hmtx[i*4+2:], uint16(lsbs[i]))
	}

	// 更新 hhea 统计与 head 包围盒。
	advanceMax := int(hh.advanceWidthMax)
	minLSB, minRSB, xMaxExtent := int(hh.minLeftSideBearing), int(hh.minRightSideBearing), int(hh.xMaxExtent)
	haveMetrics := false
	bboxXMin, bboxYMin := int32(bh.xMin), int32(bh.yMin)
	bboxXMax, bboxYMax := int32(bh.xMax), int32(bh.yMax)
	for gid := 0; gid < baseNum; gid++ {
		b := baseBoxes[gid]
		if !b.ok {
			continue
		}
		updateStats(gid, advs, lsbs, b.xMin, b.yMin, b.xMax, b.yMax, &advanceMax,
			&minLSB, &minRSB, &xMaxExtent, &haveMetrics)
		bboxXMin = min(bboxXMin, int32(b.xMin))
		bboxYMin = min(bboxYMin, int32(b.yMin))
		bboxXMax = max(bboxXMax, int32(b.xMax))
		bboxYMax = max(bboxYMax, int32(b.yMax))
	}
	for i, g := range newGlyphs {
		if g.points == 0 { // 空白字形（如空格）不参与包围盒与侧边距统计
			continue
		}
		gid := baseNum + i
		updateStats(gid, advs, lsbs, g.xMin, g.yMin, g.xMax, g.yMax, &advanceMax,
			&minLSB, &minRSB, &xMaxExtent, &haveMetrics)
		bboxXMin = min(bboxXMin, int32(g.xMin))
		bboxYMin = min(bboxYMin, int32(g.yMin))
		bboxXMax = max(bboxXMax, int32(g.xMax))
		bboxYMax = max(bboxYMax, int32(g.yMax))
	}
	if !haveMetrics {
		advanceMax = int(hh.advanceWidthMax)
		minLSB, minRSB, xMaxExtent = int(hh.minLeftSideBearing), int(hh.minRightSideBearing), int(hh.xMaxExtent)
	}
	if bboxXMax < bboxXMin {
		bboxXMin, bboxXMax = int32(bh.xMin), int32(bh.xMax)
	}
	if bboxYMax < bboxYMin {
		bboxYMin, bboxYMax = int32(bh.yMin), int32(bh.yMax)
	}

	// 完整 cmap：按输出组合过滤基础映射，再叠加补充映射（覆盖时替换）。
	finalMap := make(Cmap, len(baseMap)+len(addedMap))
	for cp, gid := range baseMap {
		if int(gid) >= baseNum {
			continue
		}
		if !keepBaseCodepoint(cp, opts.BaseCategories) {
			continue
		}
		finalMap[cp] = gid
	}
	for cp, gid := range addedMap {
		finalMap[cp] = gid
	}

	indexLocFormat := uint16(1)
	if format == FormatCFF {
		indexLocFormat = 0
	}
	headTable, err := buildHead(base.Table("head"), int16(bboxXMin), int16(bboxYMin), int16(bboxXMax), int16(bboxYMax), indexLocFormat)
	if err != nil {
		return nil, err
	}
	hheaTable, err := buildHhea(base.Table("hhea"), uint16(clampU16(advanceMax)),
		int16(clampI16(minLSB)), int16(clampI16(minRSB)), int16(clampI16(xMaxExtent)), totalGlyphs)
	if err != nil {
		return nil, err
	}
	var maxpTable []byte
	if format == FormatCFF {
		maxpTable = buildMaxpCFF(totalGlyphs)
	} else {
		maxPoints, maxContours := baseMaxPoints, baseMaxContours
		for _, g := range newGlyphs {
			maxPoints = max(maxPoints, g.points)
			maxContours = max(maxContours, g.contours)
		}
		maxpTable, err = buildMaxp(base.Table("maxp"), totalGlyphs, maxPoints, maxContours)
		if err != nil {
			return nil, err
		}
	}
	nameTable, err := buildName(base.names(), donor.names(), opts.Family)
	if err != nil {
		return nil, err
	}
	cmapTable := buildCmap(finalMap)

	// 统计首末字符与平均宽度，供 OS/2 使用。
	first, last := 0, 0
	hasBMP := false
	for cp := range finalMap {
		if cp < 0 || cp > 0xFFFF {
			continue
		}
		if !hasBMP {
			first, last, hasBMP = int(cp), int(cp), true
			continue
		}
		first = min(first, int(cp))
		last = max(last, int(cp))
	}
	for cp := range finalMap {
		if cp > 0xFFFF {
			last = 0xFFFF
			break
		}
	}
	avg := 0
	sum, cnt := 0, 0
	for _, a := range advs {
		if a == 0 {
			continue
		}
		sum += int(a)
		cnt++
	}
	if cnt > 0 {
		avg = sum / cnt
	}

	// 组装所有表：替换重建的表，删除与字形数量绑定的过时表。
	tableMap := make(map[string][]byte, len(base.tags)+8)
	for _, tag := range base.tags {
		tableMap[tag] = base.Table(tag)
	}
	for _, tag := range dropTables {
		delete(tableMap, tag)
	}
	tableMap["head"] = headTable
	tableMap["hhea"] = hheaTable
	tableMap["maxp"] = maxpTable
	tableMap["hmtx"] = hmtx
	if format == FormatCFF {
		cffTable, err := buildCFFTable(int(bh.unitsPerEm),
			[4]int16{int16(bboxXMin), int16(bboxYMin), int16(bboxXMax), int16(bboxYMax)},
			outputPostScriptName(base.names(), opts.Family), charStrings)
		if err != nil {
			return nil, fmt.Errorf("生成 CFF 表失败: %w", err)
		}
		tableMap["CFF "] = cffTable
	} else {
		tableMap["loca"] = buildLoca(loca)
		tableMap["glyf"] = glyf
	}
	tableMap["cmap"] = cmapTable
	tableMap["name"] = nameTable
	tableMap["post"] = buildPost(base.Table("post"))
	if os2 := base.Table("OS/2"); os2 != nil {
		tableMap["OS/2"] = buildOS2(os2, addedCPs, first, last, avg)
	}

	out := make([]outTable, 0, len(tableMap))
	for tag, data := range tableMap {
		if data == nil {
			continue
		}
		out = append(out, outTable{tag: tag, data: data})
	}
	report(0.94, "写出字体")
	data, err := buildSFNT(out)
	if err != nil {
		return nil, err
	}

	if scale != 1 {
		warnings = append(warnings, fmt.Sprintf("字体2字形已按 %d/%d 的 em 比例缩放。",
			bh.unitsPerEm, dh.unitsPerEm))
	}
	if di.HasColor {
		warnings = append(warnings, "字体2包含彩色字形，合并结果只保留单色轮廓。")
	}
	if skippedEmpty > 0 {
		warnings = append(warnings, fmt.Sprintf("有 %d 个字符在字体2中没有可用的单色轮廓，已跳过。", skippedEmpty))
	}
	res := &Result{
		Data: data, Family: opts.Family, Format: format, AddedGlyphs: len(newGlyphs),
		AddedChars: len(addedMap), SkippedEmpty: skippedEmpty,
		CategoryCounts: categoryCounts, Warnings: warnings, Base: bi, Donor: di,
	}
	report(1, "完成")
	return res, nil
}

var dropTables = []string{
	"DSIG", "hdmx", "LTSH", "VDMX", "vhea", "vmtx", "VORG",
	"fvar", "gvar", "cvar", "avar", "MVAR", "HVAR", "VVAR", "STAT",
	// 轮廓表按输出格式重新生成，基础字体的旧表全部丢弃。
	"glyf", "loca", "CFF ", "CFF2",
}

// keepBaseCodepoint 按输出组合过滤基础字体的 cmap 映射。空格始终保留；
// 无法归类的码位（控制符等）保持原样，避免破坏基础字体的特殊映射。
func keepBaseCodepoint(cp rune, allowed map[Category]bool) bool {
	if allowed == nil || cp == 0x20 {
		return true
	}
	cat := CategoryOf(cp)
	if cat == "" {
		return true
	}
	return allowed[cat]
}

func updateStats(gid int, advs []uint16, lsbs []int16, xMin, yMin, xMax, yMax int16,
	advanceMax, minLSB, minRSB, xMaxExtent *int, have *bool) {
	xMinI, xMaxI := int(xMin), int(xMax)
	if xMaxI == xMinI && yMin == yMax {
		return // 空白字形不参与侧边距统计
	}
	adv := int(advs[gid])
	lsb := int(lsbs[gid])
	width := xMaxI - xMinI
	if !*have {
		*advanceMax = adv
		*minLSB = lsb
		*minRSB = adv - lsb - width
		*xMaxExtent = lsb + width
		*have = true
		return
	}
	*advanceMax = max(*advanceMax, adv)
	*minLSB = min(*minLSB, lsb)
	*minRSB = min(*minRSB, adv-lsb-width)
	*xMaxExtent = max(*xMaxExtent, lsb+width)
}

// appendAligned 追加一段字形记录并把 glyf 长度补齐到 4 字节。
func appendAligned(dst, rec []byte) []byte {
	dst = append(dst, rec...)
	for len(dst)%4 != 0 {
		dst = append(dst, 0)
	}
	return dst
}

func buildLoca(offs []uint32) []byte {
	out := make([]byte, len(offs)*4)
	for i, v := range offs {
		binary.BigEndian.PutUint32(out[i*4:], v)
	}
	return out
}

func clampI16(v int) int {
	if v < -32768 {
		return -32768
	}
	if v > 32767 {
		return 32767
	}
	return v
}
