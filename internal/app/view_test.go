package app

import (
	"bytes"
	"image/png"
	"os"
	"strings"
	"testing"

	"fontmerge/internal/fontmerge"

	"github.com/egoist/mygo/ui"
)

func TestIconEmbedded(t *testing.T) {
	data := IconPNG()
	if len(data) == 0 {
		t.Fatal("应用图标为空")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("应用图标不是有效 PNG: %v", err)
	}
	if iconBitmap() == nil {
		t.Fatal("页头图标解码失败")
	}
}

func TestViewInitial(t *testing.T) {
	a := New()
	tt := ui.NewTester(a.view, 1120, 820)
	for _, want := range []string{"FontMerge", "字体1", "字体2", "选择字体文件", "开始合并"} {
		if !tt.HasText(want) {
			t.Errorf("初始视图缺少文本 %q, texts %q", want, tt.Texts())
		}
	}
	// 未选择字体时只保留入口，不展示尚不可用的配对、范围与输出。
	for _, hidden := range []string{"字型匹配", "字符模块", "输出", "就绪"} {
		if tt.HasText(hidden) {
			t.Errorf("初始视图不应出现 %q, texts %q", hidden, tt.Texts())
		}
	}
	// 默认所有模块都优先使用字体1，缺字时用字体2。
	for i, c := range fontmerge.CategoryList {
		if got := a.modules[i]; got != modeFont1First {
			t.Errorf("模块 %s 默认方式 = %d, want 字体1优先", c.Name, got)
		}
	}
}

func TestLayoutFitsMinimumWindow(t *testing.T) {
	a := New()
	const w, h = 920, 640
	tt := ui.NewTester(a.view, w, h)
	names := []string{"FontMerge", "字体1", "字体2", "开始合并"}
	rects := make([]ui.Rect, len(names))
	for i, name := range names {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("找不到 %q, texts %q", name, tt.Texts())
		}
		rects[i] = r
	}
	for i := 1; i < len(rects); i++ {
		if rects[i].Y < rects[i-1].Y {
			t.Errorf("%q 应在 %q 下方: %v < %v", names[i], names[i-1], rects[i], rects[i-1])
		}
	}
	last := rects[len(rects)-1]
	if last.Y < 0 || last.Y+last.H > h {
		t.Errorf("底部按钮超出窗口: %v, 窗口高 %d", last, h)
	}
}

func TestUtilityHelpers(t *testing.T) {
	if got := sanitizeFileName(`JetBrains Mono + 微软雅黑`); got != `JetBrains Mono + 微软雅黑` {
		t.Errorf("sanitizeFileName = %q", got)
	}
	if got := sanitizeFileName(`a/b:c*?`); strings.ContainsAny(got, `/:*?`) {
		t.Errorf("sanitizeFileName 未清理非法字符: %q", got)
	}
}

// TestManualMatchOverride 验证手动改选补充字型后配对生效。
func TestManualMatchOverride(t *testing.T) {
	regular := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`
	bold := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Bold.ttf`
	donor := `C:\Windows\Fonts\msyh.ttc`
	donorBold := `C:\Windows\Fonts\msyhbd.ttc`
	for _, p := range []string{regular, bold, donor, donorBold} {
		if _, err := os.Stat(p); err != nil {
			t.Skip("未安装示例字体")
		}
	}
	a := New()
	a.base = loadedSlot(t, regular, bold)
	a.donor = loadedSlot(t, donor, donorBold)
	a.pairs = fontmerge.MatchStyles(a.base.mergableFonts(), a.donor.mergableFonts())
	regularDonor := a.donorByLabel("Regular")
	boldDonor := a.donorByLabel("Bold")
	if regularDonor == nil || boldDonor == nil {
		t.Fatal("找不到示例补充字型")
	}
	a.overrides = map[*fontmerge.Font]*fontmerge.Font{a.pairs[0].Base: boldDonor}
	pairs := a.matchedPairs(a.base.mergableFonts(), a.donor.mergableFonts())
	if pairs[0].Donor != boldDonor || pairs[0].DonorInfo.StyleLabel() != "Bold" {
		t.Fatalf("手动配对未生效: %q", pairs[0].DonorInfo.StyleLabel())
	}
	if !a.hasOverrides() {
		t.Fatal("应记录手动配对")
	}
	delete(a.overrides, pairs[0].Base)
	pairs = a.matchedPairs(a.base.mergableFonts(), a.donor.mergableFonts())
	if pairs[0].Donor != regularDonor {
		t.Fatalf("清除手动配对后未恢复自动匹配")
	}
}

// loadedSlot 在测试中同步加载字体文件并构造槽位。
func loadedSlot(t *testing.T, paths ...string) fontSlot {
	t.Helper()
	var all []*fontmerge.Font
	for _, p := range paths {
		faces, err := fontmerge.Load(p)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, faces...)
	}
	return fontSlot{paths: paths, faces: newEntries(fontmerge.StyleFaces(all))}
}

// TestViewWithRealFonts 在本机安装了示例字体时，验证多字型自动配对与视图。
// 其他机器自动跳过。
func TestViewWithRealFonts(t *testing.T) {
	regular := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`
	bold := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Bold.ttf`
	donor := `C:\Windows\Fonts\msyh.ttc`
	donorBold := `C:\Windows\Fonts\msyhbd.ttc`
	for _, p := range []string{regular, bold, donor, donorBold} {
		if _, err := os.Stat(p); err != nil {
			t.Skip("未安装示例字体")
		}
	}
	a := New()
	a.base = loadedSlot(t, regular, bold)
	a.donor = loadedSlot(t, donor, donorBold)
	a.pairs = fontmerge.MatchStyles(a.base.mergableFonts(), a.donor.mergableFonts())
	if len(a.pairs) != 2 {
		t.Fatalf("配对数 = %d, want 2", len(a.pairs))
	}
	if got := a.pairs[0].DonorInfo.StyleLabel(); got != "Regular" {
		t.Errorf("Regular 配到 %q", got)
	}
	if got := a.pairs[1].DonorInfo.StyleLabel(); got != "Bold" {
		t.Errorf("Bold 配到 %q", got)
	}
	rep := a.representativePair()
	an, err := fontmerge.Analyze(rep.Base, rep.Donor)
	if err != nil {
		t.Fatal(err)
	}
	a.analysis = an
	a.family = fontmerge.SuggestFamily(a.base.family(), a.donor.family())
	if a.selectedChars() == 0 {
		t.Fatal("示例字体应有可补充字符")
	}
	tt := ui.NewTester(a.view, 1120, 820)
	for _, want := range []string{"JetBrainsMono Nerd Font", "Microsoft YaHei", "CJK 汉字", "字型匹配", "合并 2 个文件"} {
		if !tt.HasText(want) {
			t.Errorf("真实字体视图缺少 %q, texts %q", want, tt.Texts())
		}
	}
}
