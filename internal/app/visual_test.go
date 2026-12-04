package app

import (
	"image/png"
	"os"
	"testing"

	"fontmerge/internal/fontmerge"

	"github.com/egoist/mygo/ui"
)

// TestVisualSnapshots 生成完整界面截图，便于人工检查布局与预览效果。
// 仅在 FONTMERGE_SHOTS=1 时运行，并需要本机安装示例字体。
func TestVisualSnapshots(t *testing.T) {
	if os.Getenv("FONTMERGE_SHOTS") == "" {
		t.Skip("set FONTMERGE_SHOTS=1 to generate snapshots")
	}
	regular := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`
	bold := `C:\Windows\Fonts\JetBrainsMonoNerdFont-Bold.ttf`
	donor := `C:\Windows\Fonts\msyh.ttc`
	donorBold := `C:\Windows\Fonts\msyhbd.ttc`
	for _, p := range []string{regular, bold, donor, donorBold} {
		if _, err := os.Stat(p); err != nil {
			t.Skip(err)
		}
	}
	a := New()
	saveAt := func(name string, w, h int) {
		tt := ui.NewTester(a.view, w, h)
		file, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		if err := png.Encode(file, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	save := func(name string) { saveAt(name, 1120, 900) }
	save(".tmp-ui-empty.png")

	a.base = loadedSlot(t, regular, bold)
	a.donor = loadedSlot(t, donor, donorBold)
	a.pairs = fontmerge.MatchStyles(a.base.mergableFonts(), a.donor.mergableFonts())
	rep := a.representativePair()
	an, err := fontmerge.Analyze(rep.Base, rep.Donor)
	if err != nil {
		t.Fatal(err)
	}
	a.analysis = an
	a.applySmartModuleModes()
	a.ensureOutputChoice()
	a.family = fontmerge.SuggestFamily(a.base.family(), a.donor.family())
	a.outputDir = `C:\dev\fontmerge\.tmp-ui-output`

	save(".tmp-ui-loaded.png")
	saveAt(".tmp-ui-narrow.png", 920, 640)
	dark := ui.NewTesterWith(a.view, 1120, 900, ui.TesterOptions{Dark: true})
	file, err := os.Create(".tmp-ui-dark.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, dark.Image()); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	res, err := fontmerge.Merge(fontmerge.Options{
		Base: rep.Base, Donor: rep.Donor, Family: a.family, Categories: a.selectedMap(),
		BaseCategories: a.baseCategoriesFor(outputVariants[0]),
		Override:       a.overrideMap(),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.outputs = []mergeOutput{{
		variant: outputVariants[0], label: a.baseLabel(rep.Base),
		style: a.baseLabel(rep.Base), family: a.family,
		path: a.outputDir + `\Regular.ttf`, size: int64(len(res.Data)),
		result: res, base: rep.Base,
	}}
	a.previewStyle = a.outputs[0].label
	baseData, err := rep.Base.Standalone()
	if err != nil {
		t.Fatal(err)
	}
	baseImg, err := renderSample(baseData, a.preview.text, 26)
	if err != nil {
		t.Fatal(err)
	}
	mergedImg, err := renderSample(res.Data, a.preview.text, 26)
	if err != nil {
		t.Fatal(err)
	}
	specimenImg, missing, err := renderSpecimen(res.Data)
	if err != nil {
		t.Fatal(err)
	}
	typeImg, typeMissing, err := renderTypeSpecimen(res.Data, a.family)
	if err != nil {
		t.Fatal(err)
	}
	a.preview.baseBmp = ui.NewBitmap(baseImg)
	a.preview.mergedBmp = ui.NewBitmap(mergedImg)
	a.preview.specimenBmp = ui.NewBitmap(specimenImg)
	a.preview.missing = len(missing)
	a.preview.typeBmp = ui.NewBitmap(typeImg)
	a.preview.typeMissing = len(typeMissing)
	a.preview.renderedKey = a.outputs[0].path + "\x00" + a.preview.text
	specimenFile, err := os.Create(".tmp-ui-specimen.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(specimenFile, specimenImg); err != nil {
		_ = specimenFile.Close()
		t.Fatal(err)
	}
	if err := specimenFile.Close(); err != nil {
		t.Fatal(err)
	}
	save(".tmp-ui-result.png")

	// 全部 16 个字型：检查自动配对、排序与多列布局。
	many := []string{
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Thin.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-ExtraLight.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Light.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Regular.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Medium.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-SemiBold.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Bold.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-ExtraBold.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-ThinItalic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-ExtraLightItalic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-LightItalic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-Italic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-MediumItalic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-SemiBoldItalic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-BoldItalic.ttf`,
		`C:\Windows\Fonts\JetBrainsMonoNerdFont-ExtraBoldItalic.ttf`,
	}
	ok := true
	for _, p := range many {
		if _, err := os.Stat(p); err != nil {
			ok = false
			break
		}
	}
	if !ok {
		return
	}
	all := New()
	all.base = loadedSlot(t, many...)
	all.donor = loadedSlot(t, donor, donorBold)
	all.pairs = fontmerge.MatchStyles(all.base.mergableFonts(), all.donor.mergableFonts())
	rep = all.representativePair()
	an, err = fontmerge.Analyze(rep.Base, rep.Donor)
	if err != nil {
		t.Fatal(err)
	}
	all.analysis = an
	all.family = fontmerge.SuggestFamily(all.base.family(), all.donor.family())
	tt := ui.NewTester(all.view, 1120, 1200)
	file, err = os.Create(".tmp-ui-many.png")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := png.Encode(file, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
