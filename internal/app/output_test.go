package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fontmerge/internal/fontmerge"
)

// analysisWith 构造一份只统计 CJK 与私有区数量的分析结果。
func analysisWith(cjk, nerd int) *fontmerge.Analysis {
	an := &fontmerge.Analysis{Categories: make([]fontmerge.CategoryStat, len(fontmerge.CategoryList))}
	for i, c := range fontmerge.CategoryList {
		an.Categories[i] = fontmerge.CategoryStat{Info: c}
		switch c.Key {
		case fontmerge.CatCJK:
			an.Categories[i].Available = cjk
			an.Categories[i].Donor = cjk
		case fontmerge.CatNerd:
			an.Categories[i].Available = nerd
			an.Categories[i].Donor = nerd
		}
	}
	return an
}

func catIndex(key fontmerge.Category) int {
	for i, c := range fontmerge.CategoryList {
		if c.Key == key {
			return i
		}
	}
	return -1
}

func variantKeys(vs []outputVariant) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.key
	}
	return out
}

// TestOutputVariantsDefault 验证默认输出内容最全的单一组合，手动拆分后
// 保持用户选择，并在模块不再使用字体2时自动收回。
func TestOutputVariantsDefault(t *testing.T) {
	a := New()
	a.analysis = analysisWith(10, 5)
	a.ensureOutputChoice()
	if got := variantKeys(a.mergeVariants()); len(got) != 1 || got[0] != "all" {
		t.Fatalf("默认输出 = %v, want [all]", got)
	}

	a.SetModuleMode(catIndex(fontmerge.CatNerd), modeFont1Only)
	a.ensureOutputChoice()
	if got := variantKeys(a.mergeVariants()); len(got) != 1 || got[0] != "cjk" {
		t.Fatalf("图标模块只用字体1时输出 = %v, want [cjk]", got)
	}

	a.SetModuleMode(catIndex(fontmerge.CatNerd), modeFont1First)
	a.ToggleOutputVariant("cjk", true)
	a.ToggleOutputVariant("nf", true)
	a.ToggleOutputVariant("all", false)
	if got := variantKeys(a.mergeVariants()); len(got) != 2 || got[0] != "cjk" || got[1] != "nf" {
		t.Fatalf("手动拆分后输出 = %v, want [cjk nf]", got)
	}

	a.SetModuleMode(catIndex(fontmerge.CatNerd), modeFont1Only)
	a.ensureOutputChoice()
	if got := variantKeys(a.mergeVariants()); len(got) != 1 || got[0] != "cjk" {
		t.Fatalf("图标不可用后输出 = %v, want [cjk]", got)
	}
}

// TestSmartModuleModes 验证加载后按字符数自动切换：某一方为空时改用
// 另一方，两边都有内容时保持用户设置。
func TestSmartModuleModes(t *testing.T) {
	a := New()
	an := &fontmerge.Analysis{Categories: make([]fontmerge.CategoryStat, len(fontmerge.CategoryList))}
	for i, c := range fontmerge.CategoryList {
		an.Categories[i] = fontmerge.CategoryStat{Info: c}
		switch c.Key {
		case fontmerge.CatCJK:
			an.Categories[i].Donor = 100
		case fontmerge.CatNerd:
			an.Categories[i].Base = 50
		case fontmerge.CatLatin:
			an.Categories[i].Base, an.Categories[i].Donor = 20, 20
		}
	}
	a.analysis = an
	a.modules[catIndex(fontmerge.CatLatin)] = modeFont2First
	a.applySmartModuleModes()
	if got := a.modules[catIndex(fontmerge.CatCJK)]; got != modeFont2Only {
		t.Errorf("CJK 模块 = %d, want 仅字体2", got)
	}
	if got := a.modules[catIndex(fontmerge.CatNerd)]; got != modeFont1Only {
		t.Errorf("私有区模块 = %d, want 仅字体1", got)
	}
	if got := a.modules[catIndex(fontmerge.CatLatin)]; got != modeFont2First {
		t.Errorf("两边都有内容的模块被改动: %d", got)
	}
	if got := a.modules[catIndex(fontmerge.CatOther)]; got != modeFont1First {
		t.Errorf("两边都为空的模块 = %d, want 字体1优先", got)
	}

	// 仅字体2 的模块只计入字体2的字符，并从字体1的输出分类中剔除。
	if text, nf := a.scopeCounts(); text != 120 || nf != 50 {
		t.Errorf("输出统计 = %d/%d, want 120/50", text, nf)
	}
	if n := a.selectedChars(); n != 120 {
		t.Errorf("字体2 写入数 = %d, want 120", n)
	}
	all := a.baseCategoriesFor(outputVariants[2])
	if all == nil || all[fontmerge.CatCJK] {
		t.Errorf("仅字体2 的 CJK 模块不应保留字体1分类: %v", all)
	}
	if !all[fontmerge.CatLatin] {
		t.Error("其它模块应保留字体1分类")
	}
}

// TestVariantCategories 验证三种组合的字符分类过滤。
func TestVariantCategories(t *testing.T) {
	selected := map[fontmerge.Category]bool{
		fontmerge.CatCJK:       true,
		fontmerge.CatFullWidth: true,
		fontmerge.CatGreekCyr:  true,
		fontmerge.CatNerd:      true,
		fontmerge.CatOther:     false,
	}
	cjk := variantCategories(selected, outputVariants[0])
	if !cjk[fontmerge.CatCJK] || !cjk[fontmerge.CatFullWidth] || !cjk[fontmerge.CatGreekCyr] {
		t.Errorf("CJK 输出缺少非图标分类: %v", cjk)
	}
	if cjk[fontmerge.CatNerd] {
		t.Error("CJK 输出不应包含私有区图标")
	}
	nf := variantCategories(selected, outputVariants[1])
	if len(nf) != 1 || !nf[fontmerge.CatNerd] {
		t.Errorf("NF 输出应只含私有区图标: %v", nf)
	}
	all := variantCategories(selected, outputVariants[2])
	if len(all) != 4 || !all[fontmerge.CatNerd] {
		t.Errorf("CJK NF 输出应包含全部勾选分类: %v", all)
	}
}

// TestVariantMergeContents 用真实字体验证三种输出的内容：CJK 只含
// 非图标补充，NF 只含私有区图标，CJK NF 两者都有。缺少示例字体时跳过。
func TestVariantMergeContents(t *testing.T) {
	basePath := `C:\Windows\Fonts\msyh.ttc`
	donorPath := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`
	for _, p := range []string{basePath, donorPath} {
		if _, err := os.Stat(p); err != nil {
			t.Skip(err)
		}
	}
	a := New()
	a.base = loadedSlot(t, basePath)
	a.donor = loadedSlot(t, donorPath)
	a.pairs = a.matchedPairs(a.base.mergableFonts(), a.donor.mergableFonts())
	if len(a.pairs) == 0 {
		t.Fatal("示例字体没有可配对字型")
	}
	an, err := fontmerge.Analyze(a.pairs[0].Base, a.pairs[0].Donor)
	if err != nil {
		t.Fatal(err)
	}
	a.analysis = an
	a.outVars = map[string]bool{"cjk": true, "nf": true, "all": true}
	a.outVarsManual = true
	dir := t.TempDir()
	plans := a.mergePlans(dir)
	if len(plans) != 3 {
		t.Fatalf("输出计划 = %d, want 3", len(plans))
	}
	families := make(map[string]bool, len(plans))
	files := make(map[string]bool, len(plans))
	for _, p := range plans {
		if families[p.family] {
			t.Errorf("字体族名重复: %q", p.family)
		}
		families[p.family] = true
		// 输出组合写在文件名里，所有文件都放在输出文件夹根部。
		want := sanitizeFileName(p.family) + "-" + sanitizeFileName(p.style) + ".ttf"
		if got := filepath.Base(p.path); got != want {
			t.Errorf("文件名 = %q, want %q", got, want)
		}
		if filepath.Dir(p.path) != dir {
			t.Errorf("输出文件应在输出文件夹根部: %q", p.path)
		}
		if files[p.path] {
			t.Errorf("输出路径重复: %q", p.path)
		}
		files[p.path] = true
	}

	baseMap, err := a.pairs[0].Base.Chars()
	if err != nil {
		t.Fatal(err)
	}
	donorMap, err := a.pairs[0].Donor.Chars()
	if err != nil {
		t.Fatal(err)
	}
	var extra, icon rune
	for cp, gid := range donorMap {
		if gid == 0 || baseMap[cp] != 0 {
			continue
		}
		switch fontmerge.CategoryOf(cp) {
		case fontmerge.CatNerd:
			if icon == 0 {
				icon = cp
			}
		case fontmerge.CatGreekCyr, fontmerge.CatFullWidth:
			if extra == 0 {
				extra = cp
			}
		}
	}
	if extra == 0 || icon == 0 {
		t.Fatalf("示例字体缺少可用于断言的字符: extra=%U icon=%U", extra, icon)
	}

	selected := a.selectedMap()
	for _, p := range plans {
		res, err := fontmerge.Merge(fontmerge.Options{
			Base: p.match.Base, Donor: p.match.Donor, Family: p.family,
			Categories:     variantCategories(selected, p.variant),
			BaseCategories: variantBaseCategories(p.variant),
			Override:       a.overrideMap(),
		})
		if err != nil {
			t.Fatalf("%s 合并失败: %v", p.label, err)
		}
		faces, err := fontmerge.ParseFile(res.Data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := faces[0].Chars()
		if err != nil {
			t.Fatal(err)
		}
		hasExtra, hasIcon := cm[extra] != 0, cm[icon] != 0
		switch p.variant.key {
		case "cjk":
			if !hasExtra || hasIcon {
				t.Errorf("CJK 输出内容错误: extra=%v icon=%v", hasExtra, hasIcon)
			}
		case "nf":
			if hasExtra || !hasIcon {
				t.Errorf("NF 输出内容错误: extra=%v icon=%v", hasExtra, hasIcon)
			}
		default:
			if !hasExtra || !hasIcon {
				t.Errorf("CJK NF 输出内容错误: extra=%v icon=%v", hasExtra, hasIcon)
			}
		}
	}
}

// TestVariantSplitBaseContent 验证基础字体自带的内容也会按组合拆分：
// 以 JetBrains Nerd Font 为基础时，CJK 输出应去掉图标，NF 输出只保留
// 图标。缺少示例字体时跳过。
func TestVariantSplitBaseContent(t *testing.T) {
	basePath := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`
	donorPath := `C:\Windows\Fonts\msyh.ttc`
	for _, p := range []string{basePath, donorPath} {
		if _, err := os.Stat(p); err != nil {
			t.Skip(err)
		}
	}
	a := New()
	a.base = loadedSlot(t, basePath)
	a.donor = loadedSlot(t, donorPath)
	a.pairs = a.matchedPairs(a.base.mergableFonts(), a.donor.mergableFonts())
	if len(a.pairs) == 0 {
		t.Fatal("示例字体没有可配对字型")
	}
	an, err := fontmerge.Analyze(a.pairs[0].Base, a.pairs[0].Donor)
	if err != nil {
		t.Fatal(err)
	}
	a.analysis = an
	if !a.variantAvailable("nf") {
		t.Fatal("基础字体自带图标时 NF 输出应可用")
	}
	a.ensureOutputChoice()
	if got := a.bestVariant(); got != "all" {
		t.Fatalf("基础字体含图标时默认输出 = %q, want all", got)
	}
	a.outVars = map[string]bool{"cjk": true, "nf": true, "all": true}
	a.outVarsManual = true

	baseMap, err := a.pairs[0].Base.Chars()
	if err != nil {
		t.Fatal(err)
	}
	donorMap, err := a.pairs[0].Donor.Chars()
	if err != nil {
		t.Fatal(err)
	}
	var icon, cjk rune
	for cp, gid := range baseMap {
		if gid != 0 && fontmerge.CategoryOf(cp) == fontmerge.CatNerd && icon == 0 {
			icon = cp
		}
	}
	for cp, gid := range donorMap {
		if gid != 0 && baseMap[cp] == 0 && fontmerge.CategoryOf(cp) == fontmerge.CatCJK && cjk == 0 {
			cjk = cp
		}
	}
	if icon == 0 || cjk == 0 {
		t.Fatalf("示例字体缺少可用于断言的字符: icon=%U cjk=%U", icon, cjk)
	}

	selected := a.selectedMap()
	for _, p := range a.mergePlans(t.TempDir()) {
		res, err := fontmerge.Merge(fontmerge.Options{
			Base: p.match.Base, Donor: p.match.Donor, Family: p.family,
			Categories:     variantCategories(selected, p.variant),
			BaseCategories: variantBaseCategories(p.variant),
			Override:       a.overrideMap(),
		})
		if err != nil {
			t.Fatalf("%s 合并失败: %v", p.label, err)
		}
		faces, err := fontmerge.ParseFile(res.Data)
		if err != nil {
			t.Fatal(err)
		}
		cm, err := faces[0].Chars()
		if err != nil {
			t.Fatal(err)
		}
		hasIcon, hasCJK := cm[icon] != 0, cm[cjk] != 0
		switch p.variant.key {
		case "cjk":
			if hasIcon || !hasCJK {
				t.Errorf("CJK 输出应去图标并含 CJK: icon=%v cjk=%v", hasIcon, hasCJK)
			}
		case "nf":
			if !hasIcon || hasCJK {
				t.Errorf("NF 输出应只含图标: icon=%v cjk=%v", hasIcon, hasCJK)
			}
		default:
			if !hasIcon || !hasCJK {
				t.Errorf("CJK NF 输出应含图标与 CJK: icon=%v cjk=%v", hasIcon, hasCJK)
			}
		}
	}
}

// TestEffectiveFamilyFollowsInput 验证字体名称留空时使用建议值，输出
// 文件夹也随之变化。
func TestEffectiveFamilyFollowsInput(t *testing.T) {
	a := New()
	if got := a.effectiveFamily(); got != "Merged Font" {
		t.Errorf("无字体时 effectiveFamily = %q", got)
	}
	a.SetFamily("Maple Test")
	if got := a.effectiveFamily(); got != "Maple Test" {
		t.Errorf("effectiveFamily = %q, want Maple Test", got)
	}
	if dir := a.suggestedDir(); !strings.HasSuffix(dir, "Maple Test") {
		t.Errorf("输出文件夹 = %q, 应跟随字体名称", dir)
	}
	a.SetFamily("")
	if got := a.effectiveFamily(); got != "Merged Font" {
		t.Errorf("清空名称后 effectiveFamily = %q", got)
	}
}

// TestMergePlansFollowsOTF 验证以 OTF 为字体1时输出计划使用 .otf。
// 缺少示例字体时跳过。
func TestMergePlansFollowsOTF(t *testing.T) {
	basePath := `C:\Windows\Fonts\SourceHanSansSC-Regular.otf`
	donorPath := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`
	for _, p := range []string{basePath, donorPath} {
		if _, err := os.Stat(p); err != nil {
			t.Skip(err)
		}
	}
	a := New()
	a.base = loadedSlot(t, basePath)
	a.donor = loadedSlot(t, donorPath)
	a.pairs = a.matchedPairs(a.base.mergableFonts(), a.donor.mergableFonts())
	if len(a.pairs) == 0 {
		t.Fatal("示例字体没有可配对字型")
	}
	an, err := fontmerge.Analyze(a.pairs[0].Base, a.pairs[0].Donor)
	if err != nil {
		t.Fatal(err)
	}
	a.analysis = an
	a.outVars = map[string]bool{"all": true}
	a.outVarsManual = true
	for _, p := range a.mergePlans(t.TempDir()) {
		if got := filepath.Ext(p.path); got != ".otf" {
			t.Errorf("OTF 字体1的输出扩展名 = %q, want .otf", got)
		}
	}
}
