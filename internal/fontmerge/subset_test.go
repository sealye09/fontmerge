package fontmerge

import (
	"testing"

	"golang.org/x/image/font/sfnt"
)

// TestSubsetOnlyCJK 验证子集只保留 CJK 字形，同时保留空格与源字体度量。
func TestSubsetOnlyCJK(t *testing.T) {
	data := syntheticFont(t, "Maple Mono NF CN", 1000,
		[]rune{0, ' ', 'A', '中', '文'},
		[]testGlyph{
			{adv: 500},
			{adv: 500},
			{adv: 600, size: 200},
			{adv: 1000, size: 400},
			{adv: 1000, size: 420},
		})
	src := mustParse(t, data)
	res, err := Subset(SubsetOptions{
		Source:     src,
		Categories: map[Category]bool{CatCJK: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.AddedChars != 2 || res.AddedGlyphs != 2 {
		t.Fatalf("added = %d glyphs / %d chars, want 2/2", res.AddedGlyphs, res.AddedChars)
	}
	if _, err := sfnt.Parse(res.Data); err != nil {
		t.Fatalf("x/image 无法解析子集字体: %v", err)
	}
	mf := mustParse(t, res.Data)
	info := mf.Inspect()
	if info.Family != "Maple Mono NF CN CJK" {
		t.Errorf("family = %q", info.Family)
	}
	if info.UnitsPerEm != 1000 {
		t.Errorf("upem = %d", info.UnitsPerEm)
	}
	cm, err := mf.Chars()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cm['中']; !ok {
		t.Error("缺少 CJK 字形 中")
	}
	if _, ok := cm['文']; !ok {
		t.Error("缺少 CJK 字形 文")
	}
	if _, ok := cm['A']; ok {
		t.Error("不应保留拉丁字形 A")
	}
	if _, ok := cm[0x20]; !ok {
		t.Error("应保留空格 U+0020")
	}
	if info.NumGlyphs != 4 { // .notdef + 空格 + 2 个 CJK
		t.Errorf("numGlyphs = %d, want 4", info.NumGlyphs)
	}
	adv, _, err := mf.metrics()
	if err != nil {
		t.Fatal(err)
	}
	if got := adv[cm[0x20]]; got != 500 {
		t.Errorf("空格宽度 = %d, want 500", got)
	}
}

// TestSubsetCustomFamily 验证可指定输出字体族名。
func TestSubsetCustomFamily(t *testing.T) {
	data := syntheticFont(t, "Source Font", 1000,
		[]rune{0, 'A', '中'}, []testGlyph{{adv: 500}, {adv: 600, size: 200}, {adv: 1000, size: 400}})
	res, err := Subset(SubsetOptions{
		Source:     mustParse(t, data),
		Family:     "Maple Mono CJK",
		Categories: map[Category]bool{CatCJK: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mustParse(t, res.Data).Inspect().Family; got != "Maple Mono CJK" {
		t.Errorf("family = %q, want %q", got, "Maple Mono CJK")
	}
}
