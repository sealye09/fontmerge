// Package fontmerge 解析 TrueType / CFF 字体并合并字形集合：把补充字体中
// 基础字体缺少的字符追加到基础字体，重建 cmap、hmtx、maxp、head、name
// 等表后输出独立的 TTF 或 OTF。
//
// 轮廓支持 glyf/loca 与 CFF1；CFF2 属于可变字体范畴，会返回可读的错误
// 提示。输入 OTF 时按轮廓重新编码为二次曲线，输出格式默认跟随字体1。
package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
)

// Font 是单个字体面（TTC 中的一项或独立字体的全部表）。
// 表数据切片指向原始文件，只读。
type Font struct {
	data   []byte
	offset uint32
	tables map[string][]byte
	tags   []string
	// 文件信息（用于展示）
	filePath  string
	fileSize  int64
	faceIndex int
	faceCount int

	// CFF 表解析结果惰性缓存；Font 可能被多个 goroutine 同时读取。
	cffOnce sync.Once
	cff     *cffFont
	cffErr  error
}

// Tag 返回 4 字节表标签，例如 "glyf"、"name"。
func (f *Font) Table(tag string) []byte { return f.tables[tag] }

// Chars 返回字体的 Unicode 字符映射，供界面统计或预览使用。
func (f *Font) Chars() (Cmap, error) { return f.parseCmap() }

// GlyphContours 返回指定字形的轮廓（复合字形已展开；CFF 三次曲线已转为
// 二次曲线），主要用于调试。
func (f *Font) GlyphContours(gid int) (Contours, error) {
	r, err := newOutlineReader(f)
	if err != nil {
		return nil, err
	}
	return r.contours(gid)
}

// Standalone 把当前字体面（可能是 TTC 中的一项）重新打包成独立字体，
// 用于预览渲染等只需要单字体数据的场景。
func (f *Font) Standalone() ([]byte, error) {
	tables := make([]outTable, 0, len(f.tags))
	for _, tag := range f.tags {
		tables = append(tables, outTable{tag: tag, data: f.tables[tag]})
	}
	return buildSFNT(tables)
}

// Has 表示字体是否包含某个表。
func (f *Font) Has(tag string) bool { return f.tables[tag] != nil }

// TableTags 返回按目录顺序排列的表标签。
func (f *Font) Tags() []string { return append([]string(nil), f.tags...) }

// Path 返回来源文件路径。
func (f *Font) Path() string { return f.filePath }

// FileSize 返回来源文件字节数。
func (f *Font) FileSize() int64 { return f.fileSize }

// FaceIndex 返回该字体在文件中的面序号（独立字体为 0）。
func (f *Font) FaceIndex() int { return f.faceIndex }

// FaceCount 返回来源文件中的字体面数量。
func (f *Font) FaceCount() int { return f.faceCount }

func (f *Font) setSource(path string, size int64, index, count int) {
	f.filePath, f.fileSize, f.faceIndex, f.faceCount = path, size, index, count
}

// Load 读取字体文件，返回全部分割面（TTC 可能有多个，TTF/OTF 为一个）。
func Load(path string) ([]*Font, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取字体文件失败: %w", err)
	}
	faces, err := ParseFile(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	st, _ := os.Stat(path)
	size := int64(len(data))
	if st != nil {
		size = st.Size()
	}
	for i, f := range faces {
		f.setSource(path, size, i, len(faces))
	}
	return faces, nil
}

// ParseFile 解析内存中的字体文件；TTC 返回每个面。
func ParseFile(data []byte) ([]*Font, error) {
	if len(data) < 12 {
		return nil, errors.New("文件太小，不是有效字体")
	}
	if string(data[:4]) == "ttcf" {
		n := binary.BigEndian.Uint32(data[8:12])
		if n == 0 || n > 1024 {
			return nil, fmt.Errorf("TTC 字体面数量异常: %d", n)
		}
		need := 12 + int(n)*4
		if len(data) < need {
			return nil, errors.New("TTC 头部被截断")
		}
		offsets := make([]uint32, n)
		for i := range offsets {
			offsets[i] = binary.BigEndian.Uint32(data[12+i*4:])
		}
		faces := make([]*Font, 0, n)
		for i, off := range offsets {
			f, err := parseFace(data, off)
			if err != nil {
				return nil, fmt.Errorf("第 %d 个字体面: %w", i+1, err)
			}
			f.faceIndex, f.faceCount = i, int(n)
			faces = append(faces, f)
		}
		return faces, nil
	}
	f, err := parseFace(data, 0)
	if err != nil {
		return nil, err
	}
	return []*Font{f}, nil
}

// parseFace 解析偏移处的 sfnt 表目录。
func parseFace(data []byte, off uint32) (*Font, error) {
	if int64(off)+12 > int64(len(data)) {
		return nil, errors.New("字体偏移越界")
	}
	ver := binary.BigEndian.Uint32(data[off:])
	// 0x00010000 TrueType；"true"/"typ1" 老式 TrueType；"OTTO" CFF。
	switch ver {
	case 0x00010000, 0x74727565, 0x4F54544F: // true, OTTO
	default:
		return nil, fmt.Errorf("未知的 sfnt 版本 0x%08X", ver)
	}
	num := int(binary.BigEndian.Uint16(data[off+4:]))
	if num <= 0 || num > 512 {
		return nil, fmt.Errorf("表数量异常: %d", num)
	}
	dirEnd := int64(off) + 12 + int64(num)*16
	if dirEnd > int64(len(data)) {
		return nil, errors.New("表目录被截断")
	}
	f := &Font{data: data, offset: off, tables: make(map[string][]byte, num)}
	for i := 0; i < num; i++ {
		rec := off + 12 + uint32(i*16)
		tag := string(data[rec : rec+4])
		tOff := binary.BigEndian.Uint32(data[rec+8:])
		tLen := binary.BigEndian.Uint32(data[rec+12:])
		if int64(tOff)+int64(tLen) > int64(len(data)) {
			return nil, fmt.Errorf("表 %q 越界", tag)
		}
		if _, exists := f.tables[tag]; exists {
			return nil, fmt.Errorf("重复的表 %q", tag)
		}
		f.tables[tag] = data[tOff : tOff+tLen]
		f.tags = append(f.tags, tag)
	}
	return f, nil
}

// outlineKind 描述字体轮廓类型。
type outlineKind string

const (
	outlineTrueType outlineKind = "TrueType"
	outlineCFF      outlineKind = "CFF"
	outlineUnknown  outlineKind = "未知"
)

func (f *Font) outline() outlineKind {
	switch {
	case f.Has("glyf") && f.Has("loca"):
		return outlineTrueType
	case f.Has("CFF ") || f.Has("CFF2"):
		return outlineCFF
	default:
		return outlineUnknown
	}
}

// headInfo 是 head 表中合并需要的字段。
type headInfo struct {
	unitsPerEm      uint16
	indexLocFormat  int16
	xMin, yMin      int16
	xMax, yMax      int16
	macStyle        uint16
	fontRevision    uint32
	created, modified int64
	flags           uint16
	lowestRecPPEM   uint16
	fontDirection   int16
}

func (f *Font) head() (*headInfo, error) {
	b := f.Table("head")
	if len(b) < 54 {
		return nil, errors.New("head 表缺失或不完整")
	}
	return &headInfo{
		fontRevision:     binary.BigEndian.Uint32(b[4:]),
		flags:            binary.BigEndian.Uint16(b[16:]),
		unitsPerEm:       binary.BigEndian.Uint16(b[18:]),
		created:          int64(binary.BigEndian.Uint64(b[20:])),
		modified:         int64(binary.BigEndian.Uint64(b[28:])),
		xMin:             int16(binary.BigEndian.Uint16(b[36:])),
		yMin:             int16(binary.BigEndian.Uint16(b[38:])),
		xMax:             int16(binary.BigEndian.Uint16(b[40:])),
		yMax:             int16(binary.BigEndian.Uint16(b[42:])),
		macStyle:         binary.BigEndian.Uint16(b[44:]),
		lowestRecPPEM:    binary.BigEndian.Uint16(b[46:]),
		fontDirection:    int16(binary.BigEndian.Uint16(b[48:])),
		indexLocFormat:   int16(binary.BigEndian.Uint16(b[50:])),
	}, nil
}

// hheaInfo 是 hhea 表中合并需要的字段。
type hheaInfo struct {
	ascender          int16
	descender         int16
	lineGap           int16
	advanceWidthMax   uint16
	minLeftSideBearing  int16
	minRightSideBearing int16
	xMaxExtent        int16
	numberOfHMetrics  uint16
}

func (f *Font) hhea() (*hheaInfo, error) {
	b := f.Table("hhea")
	if len(b) < 36 {
		return nil, errors.New("hhea 表缺失或不完整")
	}
	return &hheaInfo{
		ascender:            int16(binary.BigEndian.Uint16(b[4:])),
		descender:           int16(binary.BigEndian.Uint16(b[6:])),
		lineGap:             int16(binary.BigEndian.Uint16(b[8:])),
		advanceWidthMax:     binary.BigEndian.Uint16(b[10:]),
		minLeftSideBearing:  int16(binary.BigEndian.Uint16(b[12:])),
		minRightSideBearing: int16(binary.BigEndian.Uint16(b[14:])),
		xMaxExtent:          int16(binary.BigEndian.Uint16(b[16:])),
		numberOfHMetrics:    binary.BigEndian.Uint16(b[34:]),
	}, nil
}

// numGlyphs 读取 maxp 中的字形数量。
func (f *Font) numGlyphs() (int, error) {
	b := f.Table("maxp")
	if len(b) < 6 {
		return 0, errors.New("maxp 表缺失或不完整")
	}
	n := int(binary.BigEndian.Uint16(b[4:]))
	if n == 0 {
		return 0, errors.New("字体没有字形")
	}
	return n, nil
}

// loca 返回字形偏移表（长度 numGlyphs+1）。
func (f *Font) loca() ([]uint32, error) {
	h, err := f.head()
	if err != nil {
		return nil, err
	}
	n, err := f.numGlyphs()
	if err != nil {
		return nil, err
	}
	b := f.Table("loca")
	offs := make([]uint32, n+1)
	switch h.indexLocFormat {
	case 0:
		if len(b) < (n+1)*2 {
			return nil, errors.New("loca 表长度不足")
		}
		for i := range offs {
			offs[i] = uint32(binary.BigEndian.Uint16(b[i*2:])) * 2
		}
	case 1:
		if len(b) < (n+1)*4 {
			return nil, errors.New("loca 表长度不足")
		}
		for i := range offs {
			offs[i] = binary.BigEndian.Uint32(b[i*4:])
		}
	default:
		return nil, fmt.Errorf("未知的 indexToLocFormat: %d", h.indexLocFormat)
	}
	glyfLen := uint32(len(f.Table("glyf")))
	for i := 0; i < n; i++ {
		if offs[i] > offs[i+1] || offs[i+1] > glyfLen {
			return nil, fmt.Errorf("loca 第 %d 项越界", i)
		}
	}
	return offs, nil
}

// metrics 返回每个字形的水平度量；不足 numberOfHMetrics 的字形沿用
// 最后一个前进宽度。
func (f *Font) metrics() (adv []uint16, lsb []int16, err error) {
	n, err := f.numGlyphs()
	if err != nil {
		return nil, nil, err
	}
	hh, err := f.hhea()
	if err != nil {
		return nil, nil, err
	}
	nh := int(hh.numberOfHMetrics)
	if nh <= 0 || nh > n {
		return nil, nil, fmt.Errorf("hhea.numberOfHMetrics 异常: %d", nh)
	}
	b := f.Table("hmtx")
	need := nh*4 + (n-nh)*2
	if len(b) < need {
		return nil, nil, errors.New("hmtx 表长度不足")
	}
	adv = make([]uint16, n)
	lsb = make([]int16, n)
	for i := 0; i < nh; i++ {
		adv[i] = binary.BigEndian.Uint16(b[i*4:])
		lsb[i] = int16(binary.BigEndian.Uint16(b[i*4+2:]))
	}
	for i := nh; i < n; i++ {
		adv[i] = adv[nh-1]
		lsb[i] = int16(binary.BigEndian.Uint16(b[nh*4+(i-nh)*2:]))
	}
	return adv, lsb, nil
}

// glyphBBox 读取 glyf 记录头中的包围盒；空字形返回 ok=false。
func (f *Font) glyphBBox(loca []uint32, gid int) (xMin, yMin, xMax, yMax int16, ok bool) {
	if gid < 0 || gid+1 >= len(loca) || loca[gid+1] <= loca[gid] {
		return 0, 0, 0, 0, false
	}
	glyf := f.Table("glyf")
	start, end := int(loca[gid]), int(loca[gid+1])
	if start+10 > len(glyf) || end > len(glyf) {
		return 0, 0, 0, 0, false
	}
	return int16(binary.BigEndian.Uint16(glyf[start+2:])),
		int16(binary.BigEndian.Uint16(glyf[start+4:])),
		int16(binary.BigEndian.Uint16(glyf[start+6:])),
		int16(binary.BigEndian.Uint16(glyf[start+8:])), true
}

// familyNames 从 name 表提取展示用名称。
type familyNames struct {
	family, subfamily, fullName, postScript, version string
	copyright, trademark, manufacturer, designer     string
	license, licenseURL, vendorURL, designerURL      string
}

// name 解析 name 表，优先 Windows 英文记录。
func (f *Font) names() familyNames {
	recs, strings, err := parseNameTable(f.Table("name"))
	if err != nil {
		return familyNames{}
	}
	get := func(id uint16) string {
		var fallback string
		for _, r := range recs {
			if r.nameID != id {
				continue
			}
			s := decodeNameString(r, strings)
			if s == "" {
				continue
			}
			if r.platformID == 3 && (r.languageID == 0x0409 || r.languageID == 0) {
				return s
			}
			if fallback == "" {
				fallback = s
			}
		}
		return fallback
	}
	n := familyNames{
		family:       get(1),
		subfamily:    get(2),
		fullName:     get(4),
		postScript:   get(6),
		version:      get(5),
		copyright:    get(0),
		trademark:    get(7),
		manufacturer: get(8),
		designer:     get(9),
		license:      get(13),
		licenseURL:   get(14),
		vendorURL:    get(11),
		designerURL:  get(12),
	}
	if ts := get(17); ts != "" {
		n.subfamily = ts
	}
	if tf := get(16); tf != "" {
		n.family = tf
	}
	if n.family == "" {
		n.family = n.fullName
	}
	if n.family == "" {
		n.family = "未命名字体"
	}
	return n
}
