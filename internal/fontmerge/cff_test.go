package fontmerge

import (
	"encoding/binary"
	"testing"

	"golang.org/x/image/font/sfnt"
)

// cffNumber 按 Type 2 charstring 规则编码整数操作数。
func cffNumber(v int) []byte {
	switch {
	case v >= -107 && v <= 107:
		return []byte{byte(v + 139)}
	case v >= 108 && v <= 1131:
		d := v - 108
		return []byte{byte(247 + d/256), byte(d % 256)}
	case v >= -1131 && v <= -108:
		d := -v - 108
		return []byte{byte(251 + d/256), byte(d % 256)}
	default:
		return []byte{28, byte(v >> 8), byte(v)}
	}
}

func cffOps(values []int, op byte) []byte {
	var out []byte
	for _, v := range values {
		out = append(out, cffNumber(v)...)
	}
	return append(out, op)
}

// cffRectCS 生成一个顺时针矩形的 charstring。
func cffRectCS(x0, y0, w, h int) []byte {
	var b []byte
	b = append(b, cffOps([]int{x0, y0}, 21)...) // rmoveto
	b = append(b, cffOps([]int{w, 0}, 5)...)
	b = append(b, cffOps([]int{0, h}, 5)...)
	b = append(b, cffOps([]int{-w, 0}, 5)...)
	b = append(b, cffOps([]int{0, -h}, 5)...)
	return append(b, 14) // endchar
}

// cffCubicCS 生成一段三次曲线，用于验证二次逼近。
func cffCubicCS() []byte {
	var b []byte
	b = append(b, cffOps([]int{0, 0}, 21)...)
	b = append(b, cffOps([]int{100, 0, 0, 100, -100, 0}, 8)...) // rrcurveto
	return append(b, 14)
}

// testCFFIndex 构造 CFF INDEX（固定使用 4 字节偏移）。
func testCFFIndex(items [][]byte) []byte {
	if len(items) == 0 {
		return []byte{0, 0}
	}
	offsets := make([]uint32, 0, len(items)+1)
	offsets = append(offsets, 1)
	var data []byte
	for _, it := range items {
		data = append(data, it...)
		offsets = append(offsets, uint32(len(data)+1))
	}
	out := make([]byte, 0, 3+len(offsets)*4+len(data))
	out = binary.BigEndian.AppendUint16(out, uint16(len(items)))
	out = append(out, 4)
	for _, off := range offsets {
		out = binary.BigEndian.AppendUint32(out, off)
	}
	return append(out, data...)
}

// buildTestCFF 组装一个只含 CharStrings 的最小 CFF 表。
func buildTestCFF(charStrings [][]byte) []byte {
	hdr := []byte{1, 0, 4, 4}
	name := testCFFIndex([][]byte{[]byte("TestCFF")})
	top := []byte{29, 0, 0, 0, 0, 17} // CharStrings 偏移占位
	topIdxLen := 2 + 1 + 2*4 + len(top)
	csOff := len(hdr) + len(name) + topIdxLen + 2 + 2
	binary.BigEndian.PutUint32(top[1:], uint32(csOff))
	topIdx := testCFFIndex([][]byte{top})

	var out []byte
	out = append(out, hdr...)
	out = append(out, name...)
	out = append(out, topIdx...)
	out = append(out, 0, 0) // String INDEX
	out = append(out, 0, 0) // Global Subr INDEX
	return append(out, testCFFIndex(charStrings)...)
}

// syntheticCFFFont 生成一个 CFF 轮廓的最小 OTF 风格字体。
func syntheticCFFFont(t *testing.T, family string, upem int, table []rune, charStrings [][]byte) []byte {
	t.Helper()
	if len(table) != len(charStrings) {
		t.Fatalf("字符与 charstring 数量不一致")
	}
	n := len(charStrings)

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:], 0x00010000)
	binary.BigEndian.PutUint32(head[4:], 0x00010000)
	binary.BigEndian.PutUint16(head[18:], uint16(upem))
	binary.BigEndian.PutUint16(head[46:], 8)

	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:], 0x00010000)
	binary.BigEndian.PutUint16(hhea[4:], uint16(upem*4/5))
	binary.BigEndian.PutUint16(hhea[6:], uint16(int16(-upem/5)))
	binary.BigEndian.PutUint16(hhea[10:], uint16(upem/2))
	binary.BigEndian.PutUint16(hhea[34:], uint16(n))

	maxp := make([]byte, 6)
	binary.BigEndian.PutUint32(maxp[0:], 0x00005000)
	binary.BigEndian.PutUint16(maxp[4:], uint16(n))

	hmtx := make([]byte, n*4)
	for i := 0; i < n; i++ {
		binary.BigEndian.PutUint16(hmtx[i*4:], uint16(upem/2))
	}

	cmap := make(Cmap, len(table))
	for i, cp := range table {
		if cp != 0 {
			cmap[cp] = uint16(i)
		}
	}
	names, err := buildName(familyNames{family: family, subfamily: "Regular"}, familyNames{}, family)
	if err != nil {
		t.Fatal(err)
	}
	post := make([]byte, 32)
	binary.BigEndian.PutUint32(post[0:], 0x00030000)
	os2 := make([]byte, 96)
	binary.BigEndian.PutUint16(os2[0:], 4)
	binary.BigEndian.PutUint16(os2[4:], 400)
	binary.BigEndian.PutUint16(os2[6:], 5)

	data, err := buildSFNT([]outTable{
		{"head", head}, {"hhea", hhea}, {"maxp", maxp}, {"hmtx", hmtx},
		{"cmap", buildCmap(cmap)}, {"name", names}, {"post", post},
		{"OS/2", os2}, {"CFF ", buildTestCFF(charStrings)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestDefaultOutputFormat 验证默认输出格式与扩展名跟随轮廓类型。
func TestDefaultOutputFormat(t *testing.T) {
	otf := mustParse(t, syntheticCFFFont(t, "CFF Ext", 1000,
		[]rune{0, 'A'}, [][]byte{{14}, cffRectCS(0, 0, 100, 100)}))
	if got := otf.DefaultOutputFormat(); got != FormatCFF {
		t.Errorf("CFF DefaultOutputFormat = %v, want CFF", got)
	}
	if got := otf.DefaultOutputFormat().Extension(); got != ".otf" {
		t.Errorf("CFF extension = %q, want .otf", got)
	}
	ttf := mustParse(t, syntheticFont(t, "TT Ext", 1000,
		[]rune{0, 'A'}, []testGlyph{{adv: 500}, {adv: 500, size: 100}}))
	if got := ttf.DefaultOutputFormat(); got != FormatTrueType {
		t.Errorf("TTF DefaultOutputFormat = %v, want TrueType", got)
	}
	if got := ttf.DefaultOutputFormat().Extension(); got != ".ttf" {
		t.Errorf("TTF extension = %q, want .ttf", got)
	}
}

func TestCFFContours(t *testing.T) {
	data := syntheticCFFFont(t, "CFF Test", 1000,
		[]rune{0, 'A', 'B'},
		[][]byte{{14}, cffRectCS(100, 100, 200, 200), cffCubicCS()})
	f := mustParse(t, data)
	info := f.Inspect()
	if info.Outline != "CFF" {
		t.Errorf("outline = %q", info.Outline)
	}
	if !info.Mergable {
		t.Fatalf("CFF 字体不可合并: %s", info.Problem)
	}
	cm, err := f.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['A'] != 1 || cm['B'] != 2 {
		t.Fatalf("cmap = %v", cm)
	}
	rect, err := f.GlyphContours(1)
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(rect); b != [4]int32{100, 100, 300, 300} {
		t.Errorf("矩形 bbox = %v", b)
	}
	if len(rect) != 1 || len(rect[0]) != 4 {
		t.Errorf("矩形轮廓 = %d 条 / %d 点", len(rect), len(rect[0]))
	}
	curve, err := f.GlyphContours(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(curve) != 1 {
		t.Fatalf("曲线轮廓数 = %d", len(curve))
	}
	hasOff := false
	for _, p := range curve[0] {
		if !p.On {
			hasOff = true
		}
	}
	if !hasOff {
		t.Error("三次曲线转换后应包含控制点")
	}
	if b := contourBBox(curve); b[0] != 0 || b[1] != 0 || b[2] < 70 || b[2] > 110 || b[3] < 98 || b[3] > 102 {
		t.Errorf("曲线 bbox = %v, want 约 [0 0 75~100 100]", b)
	}
}

// TestMergeCFFDonor 验证 OTF/CFF 作为字体2时轮廓能转换并合并。
func TestMergeCFFDonor(t *testing.T) {
	baseData := syntheticFont(t, "Base Font", 1000,
		[]rune{0, 'A'},
		[]testGlyph{{adv: 500}, {adv: 600, size: 200}})
	donorData := syntheticCFFFont(t, "CFF Donor", 1000,
		[]rune{0, 'A', '中'},
		[][]byte{{14}, cffRectCS(0, 0, 300, 300), cffRectCS(0, 0, 400, 400)})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)

	an, err := Analyze(base, donor)
	if err != nil {
		t.Fatal(err)
	}
	if an.Missing != 1 {
		t.Fatalf("Missing = %d, want 1", an.Missing)
	}
	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "CFF Merge",
		Categories: map[Category]bool{CatCJK: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.AddedChars != 1 || res.AddedGlyphs != 1 {
		t.Fatalf("added = %d/%d, want 1/1", res.AddedGlyphs, res.AddedChars)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析输出: %v", err)
	}
	out := mustParse(t, res.Data)
	cm, err := out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['A'] != 1 {
		t.Errorf("A gid = %d, want 1", cm['A'])
	}
	cs, err := out.GlyphContours(int(cm['中']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(cs); b != [4]int32{0, 0, 400, 400} {
		t.Errorf("中 bbox = %v", b)
	}
}

// TestMergeCFFBase 验证 CFF 字体作为字体1时可以显式转换为 TrueType。
func TestMergeCFFBase(t *testing.T) {
	baseData := syntheticCFFFont(t, "CFF Base", 1000,
		[]rune{0, 'A'},
		[][]byte{{14}, cffRectCS(0, 0, 200, 200)})
	donorData := syntheticFont(t, "TT Donor", 1000,
		[]rune{0, 'B'},
		[]testGlyph{{adv: 500}, {adv: 600, size: 150}})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)

	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "TTF From CFF",
		Categories: map[Category]bool{CatLatin: true},
		Format:     FormatTrueType,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatTrueType {
		t.Errorf("Format = %v, want TrueType", res.Format)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析输出: %v", err)
	}
	out := mustParse(t, res.Data)
	info := out.Inspect()
	if info.Outline != "TrueType" || !info.Mergable {
		t.Errorf("输出 info = %+v", info)
	}
	if out.Has("CFF ") {
		t.Error("输出不应保留 CFF 表")
	}
	cm, err := out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	ac, err := out.GlyphContours(int(cm['A']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(ac); b != [4]int32{0, 0, 200, 200} {
		t.Errorf("A bbox = %v", b)
	}
	bc, err := out.GlyphContours(int(cm['B']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(bc); b != [4]int32{-150, -150, 150, 150} {
		t.Errorf("B bbox = %v", b)
	}
}

// TestSubsetCFF 验证 CFF 子集提取会构造 TrueType 基础字体。
func TestSubsetCFF(t *testing.T) {
	data := syntheticCFFFont(t, "CFF Subset", 1000,
		[]rune{0, 'A', '中'},
		[][]byte{{14}, cffRectCS(0, 0, 200, 200), cffRectCS(0, 0, 400, 400)})
	src := mustParse(t, data)
	res, err := Subset(SubsetOptions{
		Source: src, Family: "CFF Subset CJK",
		Categories: map[Category]bool{CatCJK: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析子集: %v", err)
	}
	out := mustParse(t, res.Data)
	cm, err := out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['中'] == 0 {
		t.Error("子集缺少 CJK 字符")
	}
	if cm['A'] != 0 {
		t.Error("CJK 子集不应包含拉丁字符")
	}
	if res.Format != FormatCFF {
		t.Errorf("Format = %v, want CFF", res.Format)
	}
}

// TestMergeTrueTypeToCFF 验证 TrueType 字体可以显式输出为 CFF/OTF，
// 二次曲线经过三次曲线往返后仍保留控制点。
func TestMergeTrueTypeToCFF(t *testing.T) {
	curve := Contours{{
		{X: 0, Y: 0, On: true},
		{X: 50, Y: 100},
		{X: 100, Y: 0, On: true},
	}}
	raw, _, _, _, _, err := encodeSimpleGlyph(curve)
	if err != nil {
		t.Fatal(err)
	}
	baseData := syntheticFont(t, "TT Base", 1000,
		[]rune{0, 'A'},
		[]testGlyph{{adv: 500}, {adv: 600, raw: raw}})
	donorData := syntheticFont(t, "TT Donor", 1000,
		[]rune{0, 'B'},
		[]testGlyph{{adv: 500}, {adv: 600, size: 150}})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)

	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "OTF Out",
		Categories: map[Category]bool{CatLatin: true},
		Format:     FormatCFF,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatCFF {
		t.Errorf("Format = %v, want CFF", res.Format)
	}
	if got := string(res.Data[:4]); got != "OTTO" {
		t.Errorf("sfnt 版本 = %q, want OTTO", got)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析 OTF 输出: %v", err)
	}
	out := mustParse(t, res.Data)
	if !out.Has("CFF ") || out.Has("glyf") || out.Has("loca") {
		t.Errorf("输出表不符合 CFF：tags=%v", out.Tags())
	}
	info := out.Inspect()
	if info.Outline != "CFF" || !info.Mergable {
		t.Errorf("输出 info = %+v", info)
	}
	cm, err := out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	ac, err := out.GlyphContours(int(cm['A']))
	if err != nil {
		t.Fatal(err)
	}
	// 二次→三次转换存在整数取整误差，包围盒允许 2 个单位的偏差。
	if b := contourBBox(ac); b[0] < -2 || b[0] > 2 || b[1] < -2 || b[1] > 2 ||
		b[2] < 98 || b[2] > 102 || b[3] < 98 || b[3] > 102 {
		t.Errorf("A bbox = %v, want 约 [0 0 100 100]", b)
	}
	hasOff := false
	for _, ct := range ac {
		for _, p := range ct {
			if !p.On {
				hasOff = true
			}
		}
	}
	if !hasOff {
		t.Error("曲线轮廓往返后丢失控制点")
	}
	bc, err := out.GlyphContours(int(cm['B']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(bc); b != [4]int32{-150, -150, 150, 150} {
		t.Errorf("B bbox = %v", b)
	}
}

// TestMergeCFFOutputUpemMatrix 验证非 1000 upem 的字体输出 CFF 时会写入
// 正确的 FontMatrix，轮廓不会被二次缩放。
func TestMergeCFFOutputUpemMatrix(t *testing.T) {
	baseData := syntheticFont(t, "TT 2048", 2048,
		[]rune{0, 'A'}, []testGlyph{{adv: 1000}, {adv: 1200, size: 512}})
	donorData := syntheticFont(t, "TT 2048 Donor", 2048,
		[]rune{0, 'B'}, []testGlyph{{adv: 1000}, {adv: 1200, size: 256}})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)
	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "OTF 2048",
		Categories: map[Category]bool{CatLatin: true},
		Format:     FormatCFF,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := mustParse(t, res.Data)
	cm, err := out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	ac, err := out.GlyphContours(int(cm['A']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(ac); b != [4]int32{-512, -512, 512, 512} {
		t.Errorf("A bbox = %v, want [-512 -512 512 512]", b)
	}
	bc, err := out.GlyphContours(int(cm['B']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(bc); b != [4]int32{-256, -256, 256, 256} {
		t.Errorf("B bbox = %v, want [-256 -256 256 256]", b)
	}
}

// TestMergeCFFBaseAutoOutputsOTF 验证 CFF 基础字体默认输出 OTF。
func TestMergeCFFBaseAutoOutputsOTF(t *testing.T) {
	baseData := syntheticCFFFont(t, "CFF Base", 1000,
		[]rune{0, 'A'},
		[][]byte{{14}, cffRectCS(0, 0, 200, 200)})
	donorData := syntheticFont(t, "TT Donor", 1000,
		[]rune{0, 'B'},
		[]testGlyph{{adv: 500}, {adv: 600, size: 150}})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)

	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "OTF From CFF",
		Categories: map[Category]bool{CatLatin: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatCFF {
		t.Errorf("Format = %v, want CFF", res.Format)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析 OTF 输出: %v", err)
	}
	out := mustParse(t, res.Data)
	if !out.Has("CFF ") || out.Has("glyf") {
		t.Errorf("输出表不符合 CFF：tags=%v", out.Tags())
	}
	cm, err := out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	ac, err := out.GlyphContours(int(cm['A']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(ac); b != [4]int32{0, 0, 200, 200} {
		t.Errorf("A bbox = %v", b)
	}
	bc, err := out.GlyphContours(int(cm['B']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(bc); b != [4]int32{-150, -150, 150, 150} {
		t.Errorf("B bbox = %v", b)
	}
}
