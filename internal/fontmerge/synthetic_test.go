package fontmerge

import (
	"encoding/binary"
	"testing"

	"golang.org/x/image/font/sfnt"
)

// testGlyph 描述合成测试字体中的一个字形。
type testGlyph struct {
	adv  uint16
	size int32 // 方形轮廓的半径
	raw  []byte
}

// syntheticFont 生成一个可被本包解析和合并的最小 TrueType 字体。
func syntheticFont(t *testing.T, family string, upem int, table []rune, glyphs []testGlyph) []byte {
	t.Helper()
	return syntheticStyledFont(t, family, "Regular", upem, table, glyphs)
}

// syntheticStyledFont 与 syntheticFont 相同，但可以指定字型名。
func syntheticStyledFont(t *testing.T, family, subfamily string, upem int, table []rune, glyphs []testGlyph) []byte {
	t.Helper()
	if len(glyphs) == 0 || len(table) != len(glyphs) {
		t.Fatalf("字形与映射数量不一致")
	}
	glyf := make([]byte, 0, 4096)
	loca := make([]uint32, len(glyphs)+1)
	var advs []uint16
	var bbox [4]int32 // xMin yMin xMax yMax
	first := true
	var maxPoints, maxContours int
	for i, g := range glyphs {
		loca[i] = uint32(len(glyf))
		var rec []byte
		var pts, cts int
		if g.raw != nil {
			rec = g.raw
		} else if g.size > 0 {
			s := g.size
			cs := Contours{
				{{X: -s, Y: -s}, {X: s, Y: -s}, {X: s, Y: s}, {X: -s, Y: s}},
			}
			var xMin, yMin, xMax, yMax int16
			var err error
			rec, xMin, yMin, xMax, yMax, err = encodeSimpleGlyph(cs)
			if err != nil {
				t.Fatal(err)
			}
			pts, cts = 4, 1
			if first {
				bbox = [4]int32{int32(xMin), int32(yMin), int32(xMax), int32(yMax)}
				first = false
			} else {
				bbox[0] = min(bbox[0], int32(xMin))
				bbox[1] = min(bbox[1], int32(yMin))
				bbox[2] = max(bbox[2], int32(xMax))
				bbox[3] = max(bbox[3], int32(yMax))
			}
		}
		if rec != nil {
			glyf = append(glyf, rec...)
			for len(glyf)%4 != 0 {
				glyf = append(glyf, 0)
			}
		}
		maxPoints = max(maxPoints, pts)
		maxContours = max(maxContours, cts)
		advs = append(advs, g.adv)
	}
	loca[len(glyphs)] = uint32(len(glyf))
	if first {
		bbox = [4]int32{0, 0, int32(upem / 2), int32(upem / 2)}
	}

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:], 0x00010000)
	binary.BigEndian.PutUint32(head[4:], 0x00010000)
	binary.BigEndian.PutUint16(head[18:], uint16(upem))
	binary.BigEndian.PutUint16(head[36:], uint16(int16(bbox[0])))
	binary.BigEndian.PutUint16(head[38:], uint16(int16(bbox[1])))
	binary.BigEndian.PutUint16(head[40:], uint16(int16(bbox[2])))
	binary.BigEndian.PutUint16(head[42:], uint16(int16(bbox[3])))
	binary.BigEndian.PutUint16(head[46:], 8)
	binary.BigEndian.PutUint16(head[50:], 1)

	hmtx := make([]byte, len(glyphs)*4)
	maxAdv := 0
	for i, adv := range advs {
		binary.BigEndian.PutUint16(hmtx[i*4:], adv)
		if i < len(glyphs) && glyphs[i].raw == nil && glyphs[i].size > 0 {
			binary.BigEndian.PutUint16(hmtx[i*4+2:], uint16(-int16(glyphs[i].size)))
		}
		maxAdv = max(maxAdv, int(adv))
	}
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea[0:], 0x00010000)
	binary.BigEndian.PutUint16(hhea[4:], uint16(upem*4/5))
	binary.BigEndian.PutUint16(hhea[6:], uint16(int16(-upem/5)))
	binary.BigEndian.PutUint16(hhea[10:], uint16(maxAdv))
	binary.BigEndian.PutUint16(hhea[34:], uint16(len(glyphs)))
	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp[0:], 0x00010000)
	binary.BigEndian.PutUint16(maxp[4:], uint16(len(glyphs)))
	binary.BigEndian.PutUint16(maxp[6:], uint16(maxPoints))
	binary.BigEndian.PutUint16(maxp[8:], uint16(maxContours))

	cmap := make(Cmap, len(table))
	for i, cp := range table {
		if cp != 0 {
			cmap[cp] = uint16(i)
		}
	}
	names, err := buildName(familyNames{family: family, subfamily: subfamily}, familyNames{}, family)
	if err != nil {
		t.Fatal(err)
	}
	post := make([]byte, 32)
	binary.BigEndian.PutUint32(post[0:], 0x00030000)
	os2 := make([]byte, 96)
	binary.BigEndian.PutUint16(os2[0:], 4)
	binary.BigEndian.PutUint16(os2[2:], 500)
	binary.BigEndian.PutUint16(os2[4:], 400)
	binary.BigEndian.PutUint16(os2[6:], 5)
	binary.BigEndian.PutUint16(os2[62:], 0x40)

	data, err := buildSFNT([]outTable{
		{"head", head}, {"hhea", hhea}, {"maxp", maxp}, {"hmtx", hmtx},
		{"loca", buildLoca(loca)}, {"glyf", glyf}, {"cmap", buildCmap(cmap)},
		{"name", names}, {"post", post}, {"OS/2", os2},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustParse(t *testing.T, data []byte) *Font {
	t.Helper()
	faces, err := ParseFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(faces) != 1 {
		t.Fatalf("字体面数量 = %d", len(faces))
	}
	return faces[0]
}

func TestCmapRoundtrip(t *testing.T) {
	glyphs := []testGlyph{{adv: 600}, {adv: 600, size: 200}, {adv: 600, size: 200}, {adv: 600, size: 200}}
	table := []rune{0, 'A', '中', '文'}
	data := syntheticFont(t, "Cmap Test", 1000, table, glyphs)
	f := mustParse(t, data)
	cm, err := f.Chars()
	if err != nil {
		t.Fatal(err)
	}
	wantMap := Cmap{'A': 1, '中': 2, '文': 3}
	for cp, want := range wantMap {
		if got := cm[cp]; got != want {
			t.Errorf("%q gid = %d, want %d", cp, got, want)
		}
	}
	if _, err := sfnt.Parse(data); err != nil {
		t.Fatalf("x/image 无法解析合成字体: %v", err)
	}
}

// TestCmapDense 覆盖 format 4 的字形数组分段与 format 12 的补充平面。
func TestCmapDense(t *testing.T) {
	m := make(Cmap, 700)
	// 连续码位、字形编号不连续，迫使 format 4 使用 idRangeOffset。
	for i := 0; i < 512; i++ {
		m[rune(0x4E00+i)] = uint16(1 + (i*37)%300)
	}
	// 间隔较大的码位，形成多个分段。
	for i := 0; i < 50; i++ {
		m[rune(0x3000+i*17)] = uint16(1 + i%300)
	}
	// 补充平面字符只能由 format 12 表示。
	m[0x20000] = 311
	m[0x1F600] = 312
	data := buildCmap(m)
	f := &Font{tables: map[string][]byte{"cmap": data}}
	got, err := f.parseCmap()
	if err != nil {
		t.Fatal(err)
	}
	for cp, want := range m {
		if got[cp] != want {
			t.Fatalf("%U gid = %d, want %d", cp, got[cp], want)
		}
	}
	if len(got) != len(m) {
		t.Fatalf("mapping count = %d, want %d", len(got), len(m))
	}
}

// compositeRecord 生成一个仅含 xy 偏移组件的复合字形记录。
func compositeRecord(t *testing.T, bbox [4]int16, comps []struct {
	gid    uint16
	dx, dy int16
}) []byte {
	t.Helper()
	out := make([]byte, 10)
	binary.BigEndian.PutUint16(out[0:], 0xFFFF) // numberOfContours = -1
	binary.BigEndian.PutUint16(out[2:], uint16(bbox[0]))
	binary.BigEndian.PutUint16(out[4:], uint16(bbox[1]))
	binary.BigEndian.PutUint16(out[6:], uint16(bbox[2]))
	binary.BigEndian.PutUint16(out[8:], uint16(bbox[3]))
	for i, c := range comps {
		flags := uint16(0x0001 | 0x0002) // words + xy values
		if i != len(comps)-1 {
			flags |= 0x0020 // more components
		}
		out = binary.BigEndian.AppendUint16(out, flags)
		out = binary.BigEndian.AppendUint16(out, c.gid)
		out = binary.BigEndian.AppendUint16(out, uint16(c.dx))
		out = binary.BigEndian.AppendUint16(out, uint16(c.dy))
	}
	return out
}

func TestMergeSynthetic(t *testing.T) {
	baseData := syntheticFont(t, "Base Font", 1000,
		[]rune{0, 'A', 'B'},
		[]testGlyph{{adv: 500}, {adv: 600, size: 200}, {adv: 600, size: 250}})
	donorData := syntheticFont(t, "Donor Font", 2000,
		[]rune{0, 'A', '中', '文'},
		[]testGlyph{
			{adv: 1000},
			{adv: 1200, size: 400}, // 不应覆盖基础的 A
			{adv: 2000, size: 800},
			{adv: 2000, raw: compositeRecord(t, [4]int16{100, -900, 900, 900}, []struct {
				gid    uint16
				dx, dy int16
			}{{1, 0, 0}, {2, 100, 100}})},
		})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)
	a, err := Analyze(base, donor)
	if err != nil {
		t.Fatal(err)
	}
	if a.Missing != 2 {
		t.Fatalf("Missing = %d, want 2", a.Missing)
	}
	cats := map[Category]bool{CatCJK: true}
	res, err := Merge(Options{Base: base, Donor: donor, Family: "Merged Test", Categories: cats})
	if err != nil {
		t.Fatal(err)
	}
	if res.AddedChars != 2 || res.AddedGlyphs != 2 {
		t.Fatalf("added = %d glyphs / %d chars, want 2/2", res.AddedGlyphs, res.AddedChars)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析合并字体: %v", err)
	}
	mf := mustParse(t, res.Data)
	info := mf.Inspect()
	if info.Family != "Merged Test" {
		t.Errorf("family = %q", info.Family)
	}
	cm, err := mf.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['A'] != 1 {
		t.Fatalf("'A' gid = %d, want 1（基础字形应保留）", cm['A'])
	}
	// 基础字形轮廓保持不变。
	ac, err := mf.GlyphContours(int(cm['A']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(ac); b != [4]int32{-200, -200, 200, 200} {
		t.Errorf("基础 A bbox = %v", b)
	}
	// 补充字形按 1000/2000 缩放。
	zc, err := mf.GlyphContours(int(cm['中']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(zc); b != [4]int32{-400, -400, 400, 400} {
		t.Errorf("中 bbox = %v, want [-400 -400 400 400]", b)
	}
	// 复合字形应被展开，包含两个组件轮廓。
	wc, err := mf.GlyphContours(int(cm['文']))
	if err != nil {
		t.Fatal(err)
	}
	if len(wc) != 2 {
		t.Errorf("复合字形展开后轮廓数 = %d, want 2", len(wc))
	}
	if b := contourBBox(wc); b != [4]int32{-350, -350, 450, 450} {
		t.Errorf("文 bbox = %v, want [-350 -350 450 450]", b)
	}
}

func contourBBox(cs Contours) [4]int32 {
	b := [4]int32{1 << 30, 1 << 30, -1 << 30, -1 << 30}
	for _, ct := range cs {
		for _, p := range ct {
			b[0] = min(b[0], p.X)
			b[1] = min(b[1], p.Y)
			b[2] = max(b[2], p.X)
			b[3] = max(b[3], p.Y)
		}
	}
	return b
}

// TestMergeOverrideAndSplit 验证自定义合并：覆盖同名码位，以及按分类
// 从基础字体中拆出内容。
func TestMergeOverrideAndSplit(t *testing.T) {
	baseData := syntheticFont(t, "Base Font", 1000,
		[]rune{0, 'A', '中'},
		[]testGlyph{{adv: 500}, {adv: 600, size: 200}, {adv: 1000, size: 200}})
	donorData := syntheticFont(t, "Donor Font", 2000,
		[]rune{0, 'A', '中'},
		[]testGlyph{{adv: 1000}, {adv: 1200, size: 600}, {adv: 2000, size: 800}})
	base, donor := mustParse(t, baseData), mustParse(t, donorData)

	an, err := Analyze(base, donor)
	if err != nil {
		t.Fatal(err)
	}
	var other CategoryStat
	for _, c := range an.Categories {
		if c.Info.Key == CatLatin {
			other = c
		}
	}
	if other.Base != 1 || other.Donor != 1 || other.Available != 0 || other.Shared() != 1 {
		t.Fatalf("CatLatin 统计 = %+v, want base=1 donor=1 available=0 shared=1", other)
	}

	// 覆盖：A 改用补充字形（按 1000/2000 缩放后 bbox 为 ±300）。
	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "Override",
		Categories: map[Category]bool{CatLatin: true},
		Override:   map[Category]bool{CatLatin: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	over := mustParse(t, res.Data)
	cm, err := over.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['A'] == 1 {
		t.Fatal("覆盖后 A 仍指向基础字形")
	}
	ac, err := over.GlyphContours(int(cm['A']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(ac); b != [4]int32{-300, -300, 300, 300} {
		t.Errorf("覆盖后 A bbox = %v, want [-300 -300 300 300]", b)
	}

	// 拆分：只保留 CJK 分类时，基础字体的拉丁映射应从 cmap 移除，
	// 补充的 CJK 字符仍写入。
	split, err := Merge(Options{
		Base: base, Donor: donor, Family: "Split",
		Categories:     map[Category]bool{CatCJK: true},
		BaseCategories: map[Category]bool{CatCJK: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := mustParse(t, split.Data)
	cm, err = out.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['A'] != 0 {
		t.Errorf("CJK 输出不应保留 A, gid = %d", cm['A'])
	}
	if cm['中'] == 0 {
		t.Error("CJK 输出缺少 中")
	}

	// 仅字体2：过滤字体1的 CJK 映射后，同码位应改用字体2的字形。
	only2, err := Merge(Options{
		Base: base, Donor: donor, Family: "Font2Only",
		Categories:     map[Category]bool{CatCJK: true},
		BaseCategories: map[Category]bool{CatLatin: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	out2 := mustParse(t, only2.Data)
	cm, err = out2.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if cm['中'] == 0 {
		t.Fatal("仅字体2的 CJK 输出缺少 中")
	}
	zc, err := out2.GlyphContours(int(cm['中']))
	if err != nil {
		t.Fatal(err)
	}
	if b := contourBBox(zc); b != [4]int32{-400, -400, 400, 400} {
		t.Errorf("仅字体2的 中 bbox = %v, want [-400 -400 400 400]", b)
	}
	if cm['A'] == 0 {
		t.Error("仅字体2只影响 CJK 模块，西文应保留")
	}
}

func TestTTCParse(t *testing.T) {
	a := syntheticFont(t, "TTC One", 1000, []rune{0, 'A'}, []testGlyph{{adv: 500}, {adv: 600, size: 200}})
	b := syntheticFont(t, "TTC Two", 1000, []rune{0, 'B'}, []testGlyph{{adv: 500}, {adv: 600, size: 200}})
	offA := uint32(12 + 8)
	offB := offA + uint32(len(a))
	out := make([]byte, 12+8+len(a)+len(b))
	copy(out[0:], "ttcf")
	binary.BigEndian.PutUint32(out[4:], 0x00010000)
	binary.BigEndian.PutUint32(out[8:], 2)
	binary.BigEndian.PutUint32(out[12:], offA)
	binary.BigEndian.PutUint32(out[16:], offB)
	copy(out[offA:], a)
	copy(out[offB:], b)
	// TTC 中每张表的偏移从文件开头计算，需要把内嵌文件的表目录偏移加上基址。
	patchTTCFace(t, out, offA)
	patchTTCFace(t, out, offB)
	faces, err := ParseFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(faces) != 2 {
		t.Fatalf("faces = %d, want 2", len(faces))
	}
	if got := faces[0].Inspect().Family; got != "TTC One" {
		t.Errorf("face 0 family = %q", got)
	}
	if got := faces[1].Inspect().Family; got != "TTC Two" {
		t.Errorf("face 1 family = %q", got)
	}
	if got := faces[1].FaceCount(); got != 2 {
		t.Errorf("faceCount = %d", got)
	}
}

func patchTTCFace(t *testing.T, data []byte, off uint32) {
	t.Helper()
	n := int(binary.BigEndian.Uint16(data[off+4:]))
	for i := 0; i < n; i++ {
		p := off + 12 + uint32(i*16) + 8
		old := binary.BigEndian.Uint32(data[p:])
		binary.BigEndian.PutUint32(data[p:], old+off)
	}
}
