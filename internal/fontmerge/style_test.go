package fontmerge

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

func TestStyleFromInfo(t *testing.T) {
	cases := []struct {
		name   string
		weight int
		width  int
		italic bool
		want   Style
	}{
		{"Light", 0, 0, false, Style{Weight: 300, Width: 5}},
		{"SemiBold", 0, 0, false, Style{Weight: 600, Width: 5}},
		{"Bold Italic", 0, 0, false, Style{Weight: 700, Width: 5, Italic: true}},
		{"Condensed Medium", 0, 0, false, Style{Weight: 500, Width: 3}},
		{"Regular", 550, 0, false, Style{Weight: 550, Width: 5}},
		// OS/2 留成默认 400/5 时，名称里的字重更可信。
		{"Light Italic", 400, 5, false, Style{Weight: 300, Width: 5, Italic: true}},
		{"Bold", 400, 5, false, Style{Weight: 700, Width: 5}},
	}
	for _, tc := range cases {
		in := Info{Subfamily: tc.name, WeightClass: tc.weight, WidthClass: tc.width, Italic: tc.italic}
		if got := in.Style(); got != tc.want {
			t.Errorf("%s style = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestStyleFromFilename(t *testing.T) {
	info := Info{Path: `C:\Windows\Fonts\JetBrainsMonoNerdFont-SemiBoldItalic.ttf`}
	got := info.Style()
	if got.Weight != 600 || !got.Italic {
		t.Errorf("文件名推断 = %+v, want weight 600 italic", got)
	}
	// 完整名称也能作为回退来源。
	info = Info{FullName: "Some Nerd Font ExtraLight"}
	if got := info.Style(); got.Weight != 200 {
		t.Errorf("完整名称推断 = %+v, want weight 200", got)
	}
	// 名称表只有 Regular 时，展示名也要还原真实样式。
	info = Info{Subfamily: "Regular", Path: `C:\F\JetBrainsMonoNerdFont-LightItalic.ttf`}
	if got := info.StyleLabel(); got != "Light Italic" {
		t.Errorf("StyleLabel = %q, want Light Italic", got)
	}
}

// TestStyleLabelKeepsItalic 覆盖字型名只写字重、倾斜写在其它名称里的字体。
func TestStyleLabelKeepsItalic(t *testing.T) {
	info := Info{Subfamily: "Thin", FullName: "Some Nerd Font Thin Italic", WeightClass: 100}
	if st := info.Style(); st.Weight != 100 || !st.Italic {
		t.Fatalf("样式推断 = %+v, want weight 100 italic", st)
	}
	if got := info.StyleLabel(); got != "Thin Italic" {
		t.Errorf("StyleLabel = %q, want Thin Italic", got)
	}

	// 字重只写在族名里（Noto Sans SC 等 CJK 字体的常见做法）。
	info = Info{Family: "Noto Sans SC Thin", Subfamily: "Regular"}
	if st := info.Style(); st.Weight != 100 {
		t.Errorf("族名推断 = %+v, want weight 100", st)
	}
	if got := info.StyleLabel(); got != "Thin" {
		t.Errorf("StyleLabel = %q, want Thin", got)
	}

	// 不同字体对同一字重的拼写要统一。
	info = Info{Subfamily: "Semibold"}
	if got := info.StyleLabel(); got != "SemiBold" {
		t.Errorf("StyleLabel = %q, want SemiBold", got)
	}
}

// TestStyleItalicFromPostAngle 验证名称与 OS/2 都缺少倾斜信息时，仍能从
// 字体文件的 post.italicAngle 推断出斜体。
func TestStyleItalicFromPostAngle(t *testing.T) {
	data := syntheticFont(t, "Slanted", 1000,
		[]rune{0, 'A'}, []testGlyph{{adv: 500}, {adv: 500, size: 50}})
	data = patchTableU32(t, data, "post", 4, 0xFFF40000) // -12.0 的 16.16 定点
	info := mustParse(t, data).Inspect()
	if !info.Italic {
		t.Fatal("post.italicAngle 非零时应识别为斜体")
	}
	if got := info.StyleLabel(); got != "Italic" {
		t.Errorf("StyleLabel = %q, want Italic", got)
	}
}

func TestStyleNameCombinations(t *testing.T) {
	cases := []struct {
		st   Style
		want string
	}{
		{Style{Weight: 400, Width: 5}, "Regular"},
		{Style{Weight: 300, Width: 3, Italic: true}, "Condensed Light Italic"},
		{Style{Weight: 950, Width: 5}, "ExtraBlack"},
		{Style{Weight: 550, Width: 5}, "Medium"},
		{Style{Weight: 400, Width: 4}, "SemiCondensed"},
	}
	for _, tc := range cases {
		if got := styleName(tc.st); got != tc.want {
			t.Errorf("styleName(%+v) = %q, want %q", tc.st, got, tc.want)
		}
	}
}

// TestStyleFacesPrefersCanonicalName 验证同一字重的多个写法保留标准名称。
func TestStyleFacesPrefersCanonicalName(t *testing.T) {
	normal := mustParse(t, syntheticStyledFont(t, "Dup", "Normal", 1000,
		[]rune{'A'}, []testGlyph{{adv: 500, size: 10}}))
	regular := mustParse(t, syntheticStyledFont(t, "Dup", "Regular", 1000,
		[]rune{'A'}, []testGlyph{{adv: 500, size: 10}}))
	for _, order := range [][]*Font{{normal, regular}, {regular, normal}} {
		faces := StyleFaces(order)
		if len(faces) != 1 {
			t.Fatalf("同样式应只保留一个字体面, got %d", len(faces))
		}
		if got := faces[0].Inspect().StyleLabel(); got != "Regular" {
			t.Errorf("保留的字型名 = %q, want Regular", got)
		}
	}
}

func TestStyleScore(t *testing.T) {
	regular := Info{Subfamily: "Regular", WeightClass: 400, WidthClass: 5}
	light := Info{Subfamily: "Light", WeightClass: 300, WidthClass: 5}
	bold := Info{Subfamily: "Bold", WeightClass: 700, WidthClass: 5}
	italic := Info{Subfamily: "Italic", WeightClass: 400, WidthClass: 5, Italic: true}
	boldItalic := Info{Subfamily: "Bold Italic", WeightClass: 700, WidthClass: 5, Italic: true}

	if styleScore(regular, regular) >= styleScore(regular, light) {
		t.Error("同字重应比不同字重更接近")
	}
	if styleScore(regular, regular) >= styleScore(regular, italic) {
		t.Error("同倾斜应比不同倾斜更接近")
	}
	if styleScore(light, light) >= styleScore(light, regular) {
		t.Error("同字型名应更接近")
	}
	if styleScore(boldItalic, bold) >= styleScore(boldItalic, light) {
		t.Error("粗斜体应优先配粗体而不是细体")
	}
}

// patchWeight 修改合成字体的 OS/2 字重，用于配对测试。
func patchWeight(t *testing.T, data []byte, weight uint16) []byte {
	t.Helper()
	count := int(binary.BigEndian.Uint16(data[4:]))
	for i := 0; i < count; i++ {
		p := 12 + i*16
		if string(data[p:p+4]) != "OS/2" {
			continue
		}
		off := int(binary.BigEndian.Uint32(data[p+8:]))
		out := append([]byte(nil), data...)
		binary.BigEndian.PutUint16(out[off+4:], weight)
		return out
	}
	t.Fatal("合成字体缺少 OS/2 表")
	return nil
}

// patchTableU32 在指定表的偏移处写入一个 32 位值。
func patchTableU32(t *testing.T, data []byte, tag string, off int, v uint32) []byte {
	t.Helper()
	count := int(binary.BigEndian.Uint16(data[4:]))
	for i := 0; i < count; i++ {
		p := 12 + i*16
		if string(data[p:p+4]) != tag {
			continue
		}
		tableOff := int(binary.BigEndian.Uint32(data[p+8:]))
		out := append([]byte(nil), data...)
		binary.BigEndian.PutUint32(out[tableOff+off:], v)
		return out
	}
	t.Fatalf("合成字体缺少 %s 表", tag)
	return nil
}

func TestMatchStyles(t *testing.T) {
	build := func(weight uint16) *Font {
		data := syntheticFont(t, "Base "+string(rune('A'+weight%26)), 1000,
			[]rune{0, 'A'}, []testGlyph{{adv: 500}, {adv: 500, size: 10}})
		return mustParse(t, patchWeight(t, data, weight))
	}
	bases := []*Font{build(300), build(400), build(700)}
	donors := []*Font{build(400), build(700)}
	matches := MatchStyles(bases, donors)
	if len(matches) != len(bases) {
		t.Fatalf("配对数 = %d, want %d", len(matches), len(bases))
	}
	want := []int{400, 400, 700}
	for i, m := range matches {
		if got := m.DonorInfo.WeightClass; got != want[i] {
			t.Errorf("第 %d 组配到字重 %d, want %d", i+1, got, want[i])
		}
	}
}

// TestMatchStylesNameOverridesInconsistentWeight 覆盖不同厂商 OS/2 字重
// 刻度不一致的情况：补充字体把 Thin 记为 250、ExtraLight 记为 275 时，
// ExtraLight 仍应配到 ExtraLight，而不是数值更接近的 Thin。
func TestMatchStylesNameOverridesInconsistentWeight(t *testing.T) {
	build := func(sub string, weight uint16) *Font {
		data := syntheticStyledFont(t, "Name Scale", sub, 1000,
			[]rune{0, 'A'}, []testGlyph{{adv: 500}, {adv: 500, size: 10}})
		return mustParse(t, patchWeight(t, data, weight))
	}
	bases := []*Font{build("ExtraLight", 200), build("ExtraLight Italic", 200)}
	donors := []*Font{
		build("Thin", 250), build("Thin Italic", 250),
		build("ExtraLight", 275), build("ExtraLight Italic", 275),
	}
	matches := MatchStyles(bases, donors)
	want := []string{"ExtraLight", "ExtraLight Italic"}
	for i, m := range matches {
		if got := m.DonorInfo.Subfamily; got != want[i] {
			t.Errorf("第 %d 组配到 %q, want %q", i+1, got, want[i])
		}
	}
}

func TestStyleFacesDeduplicates(t *testing.T) {
	a := mustParse(t, syntheticFont(t, "Dup", 1000, []rune{'A'}, []testGlyph{{adv: 500, size: 10}}))
	b := mustParse(t, syntheticFont(t, "Dup", 1000, []rune{'B'}, []testGlyph{{adv: 500, size: 10}}))
	faces := StyleFaces([]*Font{a, b})
	if len(faces) != 1 || faces[0] != a {
		t.Fatalf("同字重字体面应只保留第一个, got %d", len(faces))
	}
}

// TestNerdCategory 验证私有区字符归类为 Nerd Font 图标，且默认不勾选。
func TestNerdCategory(t *testing.T) {
	cases := map[rune]Category{
		0xE0A0:  CatNerd,
		0xF0001: CatNerd,
		0x4E2D:  CatCJK,
		0x3042:  CatKana,
		0xD800:  "",
	}
	for cp, want := range cases {
		if got := CategoryOf(cp); got != want {
			t.Errorf("CategoryOf(%U) = %q, want %q", cp, got, want)
		}
	}
	if DefaultCategories()[CatNerd] {
		t.Error("私有区图标不应默认勾选")
	}
}

// TestMergeNerdGlyph 验证勾选私有区后能真正合并 Nerd Font 图标。
func TestMergeNerdGlyph(t *testing.T) {
	base := mustParse(t, syntheticFont(t, "Base", 1000,
		[]rune{0, 'A'}, []testGlyph{{adv: 500}, {adv: 500, size: 100}}))
	donor := mustParse(t, syntheticFont(t, "Nerd", 1000,
		[]rune{0, 0xE0A0}, []testGlyph{{adv: 500}, {adv: 600, size: 120}}))
	an, err := Analyze(base, donor)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range an.Categories {
		if c.Info.Key == CatNerd {
			found = true
			if c.Available != 1 {
				t.Errorf("私有区可用字符 = %d, want 1", c.Available)
			}
		}
	}
	if !found {
		t.Fatal("分析结果缺少私有区分类")
	}
	res, err := Merge(Options{
		Base: base, Donor: donor, Family: "Nerd Merge",
		Categories: map[Category]bool{CatNerd: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.AddedChars != 1 {
		t.Fatalf("补充字符 = %d, want 1", res.AddedChars)
	}
	out, err := ParseFile(res.Data)
	if err != nil {
		t.Fatal(err)
	}
	cmap, err := out[0].parseCmap()
	if err != nil {
		t.Fatal(err)
	}
	if gid := cmap[0xE0A0]; gid == 0 {
		t.Error("输出字体缺少 U+E0A0 映射")
	}
}

func TestBuildNameKeepsStyle(t *testing.T) {
	read := func(sub string) map[uint16]string {
		data, err := buildName(familyNames{family: "Inter", subfamily: sub, version: "Version 1.0"},
			familyNames{}, "Merged")
		if err != nil {
			t.Fatal(err)
		}
		recs, storage, err := parseNameTable(data)
		if err != nil {
			t.Fatal(err)
		}
		got := make(map[uint16]string)
		for _, r := range recs {
			if r.platformID == 3 && r.languageID == 0x0409 {
				got[r.nameID] = decodeNameString(r, storage)
			}
		}
		return got
	}

	light := read("Light")
	want := map[uint16]string{
		1: "Merged Light", 2: "Regular", 6: "Merged-Light", 16: "Merged", 17: "Light",
	}
	for id, w := range want {
		if light[id] != w {
			t.Errorf("Light name %d = %q, want %q", id, light[id], w)
		}
	}
	regular := read("Regular")
	if regular[1] != "Merged" || regular[2] != "Regular" || regular[6] != "Merged-Regular" {
		t.Errorf("Regular name 表错误: %v", regular)
	}
	lightItalic := read("Light Italic")
	if lightItalic[1] != "Merged Light" || lightItalic[2] != "Italic" || lightItalic[17] != "Light Italic" {
		t.Errorf("Light Italic name 表错误: %v", lightItalic)
	}
	if lightItalic[6] != "Merged-Light-Italic" {
		t.Errorf("Light Italic PostScript = %q", lightItalic[6])
	}

	long := strings.Repeat("VeryLongFamilyName", 6)
	longBold := postScriptNameFor(long, "Bold")
	longLight := postScriptNameFor(long, "Light")
	if longBold == longLight || len(longBold) > 63 || len(longLight) > 63 {
		t.Errorf("长族名的 PostScript 名冲突: %q / %q", longBold, longLight)
	}
	if !strings.HasSuffix(longBold, "-Bold") || !strings.HasSuffix(longLight, "-Light") {
		t.Errorf("字型名被截断: %q / %q", longBold, longLight)
	}
}

// TestMergeKeepsStyles 用真实字体验证批量合并时每个字型都保留自己的名称，
// 且输出可被独立解析。未安装示例字体时跳过。
func TestMergeKeepsStyles(t *testing.T) {
	basePaths := []string{
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Bold.ttf`,
	}
	donorPaths := []string{
		`C:\Windows\Fonts\msyh.ttc`,
		`C:\Windows\Fonts\msyhbd.ttc`,
	}
	for _, p := range append(append([]string{}, basePaths...), donorPaths...) {
		if _, err := os.Stat(p); err != nil {
			t.Skip("未安装示例字体")
		}
	}
	var bases, donors []*Font
	for _, p := range basePaths {
		faces, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		bases = append(bases, StyleFaces(faces)...)
	}
	for _, p := range donorPaths {
		faces, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		donors = append(donors, StyleFaces(faces)...)
	}
	matches := MatchStyles(bases, donors)
	if len(matches) != 2 {
		t.Fatalf("配对数 = %d, want 2", len(matches))
	}
	wantStyles := []string{"Regular", "Bold"}
	for i, m := range matches {
		res, err := Merge(Options{
			Base: m.Base, Donor: m.Donor, Family: "Test Family",
			Categories: map[Category]bool{CatCJK: true},
		})
		if err != nil {
			t.Fatal(err)
		}
		faces, err := ParseFile(res.Data)
		if err != nil {
			t.Fatal(err)
		}
		info := faces[0].Inspect()
		if info.Subfamily != wantStyles[i] {
			t.Errorf("第 %d 个字型名 = %q, want %q", i+1, info.Subfamily, wantStyles[i])
		}
		name := faces[0].names()
		wantPS := "Test-Family-" + wantStyles[i]
		if name.postScript != wantPS {
			t.Errorf("PostScript 名 = %q, want %q", name.postScript, wantPS)
		}
		if res.AddedChars == 0 {
			t.Errorf("%s 没有补充字符", wantStyles[i])
		}
	}
}
