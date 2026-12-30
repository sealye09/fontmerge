// Package app 组装 FontMerge 的界面状态与动作：选择字体、自动匹配字型、
// 分析可补充范围、后台合并与预览。视图（view.go）只读状态；所有变更都
// 通过 dispatch 提交到主线程执行。
package app

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fontmerge/internal/fontmerge"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font/opentype"
)

// faceEntry 是一个已加载并检查过的字体面。
type faceEntry struct {
	font  *fontmerge.Font
	info  fontmerge.Info
	label string // 槽位内唯一的字型名
}

// fontSlot 是一组字体文件（基础字体或补充字体）。一个文件可能包含多个
// 字体面；同字重、同倾斜的重复面只保留第一个。
type fontSlot struct {
	paths   []string
	faces   []faceEntry
	loading bool
	err     string
	gen     int
}

// usable 表示槽位中至少有一个可参与合并的字体面。
func (s *fontSlot) usable() bool {
	if s.loading {
		return false
	}
	for _, e := range s.faces {
		if e.info.Problem == "" {
			return true
		}
	}
	return false
}

// mergableFonts 返回可参与匹配的字体面。
func (s *fontSlot) mergableFonts() []*fontmerge.Font {
	out := make([]*fontmerge.Font, 0, len(s.faces))
	for _, e := range s.faces {
		if e.info.Mergable {
			out = append(out, e.font)
		}
	}
	return out
}

// family 返回槽位的字体族名，优先使用第一个字体面的名称。
func (s *fontSlot) family() string {
	for _, e := range s.faces {
		if e.info.Family != "" {
			return e.info.Family
		}
	}
	if len(s.paths) > 0 {
		return filepath.Base(s.paths[0])
	}
	return ""
}

func (s *fontSlot) styleNames() []string {
	out := make([]string, 0, len(s.faces))
	for _, e := range s.faces {
		out = append(out, e.label)
	}
	return out
}

// reset 清空槽位；gen 递增让进行中的加载结果失效。
func (s *fontSlot) reset() {
	s.gen++
	s.paths, s.faces = nil, nil
	s.loading = false
	s.err = ""
}

// newEntries 为字体面生成展示信息，并在字型名重复时补上族名或字重。
func newEntries(faces []*fontmerge.Font) []faceEntry {
	entries := make([]faceEntry, 0, len(faces))
	for _, f := range faces {
		info := f.Inspect()
		entries = append(entries, faceEntry{font: f, info: info, label: info.StyleLabel()})
	}
	counts := make(map[string]int, len(entries))
	for _, e := range entries {
		counts[e.label]++
	}
	for i := range entries {
		if counts[entries[i].label] < 2 {
			continue
		}
		fam := strings.TrimSpace(entries[i].info.Family)
		if fam != "" && fam != entries[i].label {
			entries[i].label = fam + " " + entries[i].label
		} else {
			st := entries[i].info.Style()
			entries[i].label = fmt.Sprintf("%s %d/%d", entries[i].label, st.Weight, st.Width)
		}
	}
	return entries
}

// outputVariant 是一种输出内容组合：CJK、NF 与两者合并。
type outputVariant struct {
	key   string
	label string
}

var outputVariants = []outputVariant{
	{"cjk", "CJK"},
	{"nf", "NF"},
	{"all", "CJK NF"},
}

// moduleMode 是一个字符模块的合并方式。默认使用字体1，没有的码位用
// 字体2补上；也可以反过来让字体2优先，或只使用其中一个字体。
type moduleMode int

const (
	modeFont1Only  moduleMode = iota // 仅字体1
	modeFont1First                   // 字体1优先，缺字用字体2
	modeFont2First                   // 字体2优先，缺字用字体1
	modeFont2Only                    // 仅字体2
)

var moduleModeLabels = []string{"仅字体1", "字体1优先", "字体2优先", "仅字体2"}

func (m moduleMode) usesFont2() bool  { return m != modeFont1Only }
func (m moduleMode) font2First() bool { return m == modeFont2First }
func (m moduleMode) font2Only() bool  { return m == modeFont2Only }

// mergeOutput 是一个已生成的字体文件。
type mergeOutput struct {
	variant outputVariant
	label   string
	style   string
	family  string
	path    string
	size    int64
	result  *fontmerge.Result
	base    *fontmerge.Font
}

// toastKind 是轻提示的语义类型。
type toastKind string

const (
	toastInfo    toastKind = "info"
	toastSuccess toastKind = "success"
	toastError   toastKind = "error"
)

type toastMsg struct {
	kind toastKind
	text string
}

// previewState 是合并结果的效果预览。
type previewState struct {
	text        string
	baseBmp     *ui.Bitmap
	mergedBmp   *ui.Bitmap
	baseErr     string
	mergedErr   string
	specimenBmp *ui.Bitmap
	missing     int
	specimenErr string
	typeBmp     *ui.Bitmap
	typeMissing int
	typeErr     string
	busy        bool
	gen         int
	dirty       bool
	lastEdit    time.Time
	renderedKey string
}

// App 是窗口展示的全部状态。仅在主线程读写。
type App struct {
	win      *mygo.Window
	dispatch func(func())

	base, donor fontSlot
	pairs       []fontmerge.Match
	overrides   map[*fontmerge.Font]*fontmerge.Font // 基础字型 → 手动指定的补充字型

	analysis    *fontmerge.Analysis
	analysisErr string
	analyzing   bool
	analyzeGen  int

	modules []moduleMode // 与 fontmerge.CategoryList 同序

	family        string
	outputDir     string
	defaultSample string
	outVars       map[string]bool // 输出内容组合
	outVarsManual bool            // 用户是否手动改过输出组合

	running      bool
	stage        string
	progress     float64
	jobGen       int
	outputs      []mergeOutput
	mergeErrs    []string
	previewStyle string
	message      string
	failed       bool

	preview previewState
	toasts  []toastMsg
}

// New 创建应用状态。
func New() *App {
	a := &App{
		defaultSample: "JetBrains Mono 字体合并 中文测试 日本語のテキスト Ελληνικά",
		outVars:       map[string]bool{"cjk": true},
	}
	a.modules = make([]moduleMode, len(fontmerge.CategoryList))
	for i := range a.modules {
		a.modules[i] = modeFont1First
	}
	a.preview.text = a.defaultSample
	a.dispatch = func(f func()) {
		if a.win != nil {
			a.win.Update(f)
			return
		}
		f()
	}
	return a
}

// SetWindow 绑定窗口句柄。
func (a *App) SetWindow(w *mygo.Window) { a.win = w }

// View 返回窗口内容。
func (a *App) View() *ui.Content { return ui.View(a.view) }

// PickBase 打开对话框选择基础字体。
func (a *App) PickBase() {
	if a.running {
		return
	}
	a.pickFonts(&a.base)
}

// PickDonor 打开对话框选择补充字体。
func (a *App) PickDonor() {
	if a.running {
		return
	}
	a.pickFonts(&a.donor)
}

// ClearBase 清空基础字体。
func (a *App) ClearBase() {
	if a.running {
		return
	}
	a.base.reset()
	a.overrides = nil
	a.modules = defaultModuleModes()
	a.family = ""
	a.clearResult()
	a.refreshAnalysis()
}

// ClearDonor 清空补充字体。
func (a *App) ClearDonor() {
	if a.running {
		return
	}
	a.donor.reset()
	a.overrides = nil
	a.modules = defaultModuleModes()
	a.clearResult()
	a.refreshAnalysis()
}

// pickFonts 打开字体文件对话框（可多选），选中后加载整组字型。
func (a *App) pickFonts(slot *fontSlot) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.win,
			Title:    "选择字体文件",
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: "字体文件", Extensions: []string{"ttf", "ttc", "otf", "otc"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return // 用户取消
		}
		a.dispatch(func() { a.loadFonts(slot, paths) })
	}()
}

// loadFonts 在后台读取一组字体文件，合并其中的字体面并自动去重排序。
func (a *App) loadFonts(slot *fontSlot, paths []string) {
	if len(paths) == 0 {
		return
	}
	slot.gen++
	gen := slot.gen
	slot.loading = true
	slot.err = ""
	slot.paths = paths
	slot.faces = nil
	a.overrides = nil
	a.modules = defaultModuleModes()
	a.clearResult()
	a.invalidateAnalysis()
	go func() {
		var all []*fontmerge.Font
		var errs []string
		for _, p := range paths {
			faces, err := fontmerge.Load(p)
			if err != nil {
				errs = append(errs, filepath.Base(p)+"："+err.Error())
				continue
			}
			all = append(all, faces...)
		}
		faces := fontmerge.StyleFaces(all)
		a.dispatch(func() {
			if gen != slot.gen {
				return
			}
			slot.loading = false
			slot.faces = newEntries(faces)
			slot.err = strings.Join(errs, "\n")
			a.clearResult()
			a.refreshAnalysis()
		})
	}()
}

// familySuggestion 返回字体名称输入框的建议值：两个字体都就绪时为
// 「基础字体 + 补充字体」，否则为空。
func (a *App) familySuggestion() string {
	if len(a.base.faces) == 0 || len(a.donor.faces) == 0 {
		return ""
	}
	return fontmerge.SuggestFamily(a.base.family(), a.donor.family())
}

// effectiveFamily 返回实际使用的字体名称：用户输入优先，留空时用建议名。
func (a *App) effectiveFamily() string {
	if name := strings.TrimSpace(a.family); name != "" {
		return name
	}
	if name := strings.TrimSpace(a.familySuggestion()); name != "" {
		return name
	}
	return "Merged Font"
}

// invalidateAnalysis 丢弃进行中的统计结果与现有配对。
func (a *App) invalidateAnalysis() {
	a.analyzeGen++
	a.analysis = nil
	a.analysisErr = ""
	a.analyzing = false
	a.pairs = nil
}

// refreshAnalysis 先按样式自动配对，再统计代表字型的可补充字符。
func (a *App) refreshAnalysis() {
	a.invalidateAnalysis()
	bases := a.base.mergableFonts()
	donors := a.donor.mergableFonts()
	if len(bases) == 0 || len(donors) == 0 {
		return
	}
	a.pairs = a.matchedPairs(bases, donors)
	if len(a.pairs) == 0 {
		a.analysisErr = "没有可配对的字型"
		return
	}
	gen := a.analyzeGen
	representative := a.representativePair()
	a.analyzing = true
	go func() {
		an, err := fontmerge.Analyze(representative.Base, representative.Donor)
		a.dispatch(func() {
			if gen != a.analyzeGen {
				return
			}
			a.analyzing = false
			if err != nil {
				a.analysisErr = err.Error()
				return
			}
			a.analysis = an
			a.applySmartModuleModes()
			a.ensureOutputChoice()
		})
	}()
}

// representativePair 选取用于统计与范围展示的配对，优先 Regular。
func (a *App) representativePair() fontmerge.Match {
	for _, m := range a.pairs {
		st := m.BaseInfo.Style()
		if st.Weight == 400 && !st.Italic && st.Width == 5 {
			return m
		}
	}
	return a.pairs[0]
}

// matchedPairs 在自动配对基础上应用手动选择。手动指定的字体面在重新
// 加载字体后可能已失效，这时回退到自动配对。
func (a *App) matchedPairs(bases, donors []*fontmerge.Font) []fontmerge.Match {
	pairs := fontmerge.MatchStyles(bases, donors)
	if len(a.overrides) == 0 {
		return pairs
	}
	infos := make(map[*fontmerge.Font]fontmerge.Info, len(donors))
	for _, d := range donors {
		infos[d] = d.Inspect()
	}
	for i := range pairs {
		donor, ok := a.overrides[pairs[i].Base]
		if !ok {
			continue
		}
		info, ok := infos[donor]
		if !ok {
			delete(a.overrides, pairs[i].Base)
			continue
		}
		pairs[i].Donor = donor
		pairs[i].DonorInfo = info
		pairs[i].Score = 0
	}
	return pairs
}

// SetMatchDonor 为某个基础字型手动指定补充字型。重新选中自动配对给出
// 的同一个字型时，恢复该字型的自动匹配。
func (a *App) SetMatchDonor(base, donor *fontmerge.Font) {
	if a.running || base == nil || donor == nil {
		return
	}
	auto := fontmerge.MatchStyles([]*fontmerge.Font{base}, a.donor.mergableFonts())
	if len(auto) > 0 && auto[0].Donor == donor {
		delete(a.overrides, base)
	} else {
		if a.overrides == nil {
			a.overrides = make(map[*fontmerge.Font]*fontmerge.Font)
		}
		a.overrides[base] = donor
	}
	a.clearResult()
	a.refreshAnalysis()
}

// ResetMatches 清除全部手动配对，恢复自动匹配。
func (a *App) ResetMatches() {
	if a.running || len(a.overrides) == 0 {
		return
	}
	a.overrides = nil
	a.clearResult()
	a.refreshAnalysis()
}

// hasOverrides 表示当前存在手动指定的配对。
func (a *App) hasOverrides() bool { return len(a.overrides) > 0 }

// SetFamily 记录用户编辑的字体名称；留空时界面显示建议名称。
func (a *App) SetFamily(name string) {
	a.family = name
}

// defaultModuleModes 返回默认模块设置：所有模块都使用字体1，缺字时用
// 字体2补上。
func defaultModuleModes() []moduleMode {
	m := make([]moduleMode, len(fontmerge.CategoryList))
	for i := range m {
		m[i] = modeFont1First
	}
	return m
}

// ResetModules 恢复默认模块设置。
func (a *App) ResetModules() {
	a.modules = defaultModuleModes()
	a.ensureOutputChoice()
	a.clearResult()
}

// applySmartModuleModes 在字体加载完成后按内容自动选择模块来源：某一方
// 字符数为 0 时切换到另一方；两边都有内容时保持当前设置。
func (a *App) applySmartModuleModes() {
	if a.analysis == nil {
		return
	}
	for i := range a.modules {
		if i >= len(a.analysis.Categories) {
			break
		}
		st := a.analysis.Categories[i]
		switch {
		case st.Base == 0 && st.Donor > 0:
			a.modules[i] = modeFont2Only
		case st.Donor == 0 && st.Base > 0:
			a.modules[i] = modeFont1Only
		}
	}
}

// SetAllModuleModes 把全部模块设为同一种合并方式。
func (a *App) SetAllModuleModes(mode moduleMode) {
	if a.running {
		return
	}
	for i := range a.modules {
		a.modules[i] = mode
	}
	a.ensureOutputChoice()
	a.clearResult()
}

// SetModuleMode 设置单个字符模块的合并方式。
func (a *App) SetModuleMode(i int, mode moduleMode) {
	if a.running || i < 0 || i >= len(a.modules) || a.modules[i] == mode {
		return
	}
	a.modules[i] = mode
	a.ensureOutputChoice()
	a.clearResult()
}

// selectedChars 返回字体2实际写入的字符数：字体1优先时只算字体1缺失
// 的码位，字体2优先时再加上两者重叠的码位，仅字体2时写入全部码位。
func (a *App) selectedChars() int {
	if a.analysis == nil {
		return 0
	}
	n := 0
	for i := range a.modules {
		if i >= len(a.analysis.Categories) {
			break
		}
		st := a.analysis.Categories[i]
		switch a.modules[i] {
		case modeFont1First:
			n += st.Available
		case modeFont2First:
			n += st.Available + st.Shared()
		case modeFont2Only:
			n += st.Donor
		}
	}
	return n
}

// categoryTotals 返回两个字体在各模块中的字符总数。
func (a *App) categoryTotals() (base, donor int) {
	if a.analysis == nil {
		return 0, 0
	}
	for _, st := range a.analysis.Categories {
		base += st.Base
		donor += st.Donor
	}
	return base, donor
}

// selectedMap 返回需要从字体2取字的模块。
func (a *App) selectedMap() map[fontmerge.Category]bool {
	m := make(map[fontmerge.Category]bool, len(fontmerge.CategoryList))
	for i, c := range fontmerge.CategoryList {
		if i < len(a.modules) && a.modules[i].usesFont2() {
			m[c.Key] = true
		}
	}
	return m
}

// overrideMap 返回字体2优先、需要覆盖字体1同名码位的模块。
func (a *App) overrideMap() map[fontmerge.Category]bool {
	m := make(map[fontmerge.Category]bool, len(fontmerge.CategoryList))
	for i, c := range fontmerge.CategoryList {
		if i < len(a.modules) && a.modules[i].font2First() {
			m[c.Key] = true
		}
	}
	return m
}

// scopeCounts 把输出内容拆成「文字」与「NF 图标」两部分，包含字体1
// 自带的字符：拆分时字体1的内容也会按组合分别写入。
func (a *App) scopeCounts() (text, nf int) {
	if a.analysis == nil {
		return 0, 0
	}
	for i, c := range fontmerge.CategoryList {
		if i >= len(a.analysis.Categories) {
			break
		}
		st := a.analysis.Categories[i]
		base, add := st.Base, 0
		switch a.modules[i] {
		case modeFont1First, modeFont2First:
			// 两种优先方式写入的码位集合相同，只是重叠码位的字形来源不同。
			add = st.Available
		case modeFont2Only:
			base, add = 0, st.Donor
		}
		if c.Key == fontmerge.CatNerd {
			nf += base + add
		} else {
			text += base + add
		}
	}
	return text, nf
}

// variantAvailable 表示某个输出组合当前是否有可写出的内容。CJK 与 NF
// 都能拆分基础字体自带的字符，因此不再只依赖补充字体。
func (a *App) variantAvailable(key string) bool {
	text, nf := a.scopeCounts()
	switch key {
	case "cjk":
		return text > 0
	case "nf":
		return nf > 0
	case "all":
		return text > 0 || nf > 0
	}
	return false
}

// bestVariant 返回内容最全的单一输出组合。
func (a *App) bestVariant() string {
	text, nf := a.scopeCounts()
	switch {
	case text > 0 && nf > 0:
		return "all"
	case nf > 0:
		return "nf"
	case text > 0:
		return "cjk"
	}
	return ""
}

// mergeVariants 返回按固定顺序排列的已选输出组合。
func (a *App) mergeVariants() []outputVariant {
	out := make([]outputVariant, 0, len(outputVariants))
	for _, v := range outputVariants {
		if a.outVars[v.key] && a.variantAvailable(v.key) {
			out = append(out, v)
		}
	}
	return out
}

// ensureOutputChoice 在用户未手动选择时默认使用内容最全的单一组合；
// 用户改过勾选后只剔除已经不可用的组合。
func (a *App) ensureOutputChoice() {
	if a.outVars == nil {
		a.outVars = make(map[string]bool, len(outputVariants))
	}
	if a.outVarsManual {
		for _, v := range outputVariants {
			if a.outVars[v.key] && !a.variantAvailable(v.key) {
				delete(a.outVars, v.key)
			}
		}
		for _, v := range outputVariants {
			if a.outVars[v.key] {
				return
			}
		}
		a.outVarsManual = false
	}
	for key := range a.outVars {
		delete(a.outVars, key)
	}
	if best := a.bestVariant(); best != "" {
		a.outVars[best] = true
	}
}

// ToggleOutputVariant 记录用户手动选择的输出组合。
func (a *App) ToggleOutputVariant(key string, on bool) {
	if a.running {
		return
	}
	if a.outVars == nil {
		a.outVars = make(map[string]bool, len(outputVariants))
	}
	a.outVars[key] = on
	a.outVarsManual = true
	for _, v := range outputVariants {
		if a.outVars[v.key] {
			a.clearResult()
			return
		}
	}
	// 全部取消时回到默认组合，避免没有可输出的内容。
	a.outVarsManual = false
	a.ensureOutputChoice()
	a.clearResult()
}

// variantCategories 按输出组合过滤勾选分类。NF 只写私有区图标，CJK 写
// 除图标外的全部内容，CJK NF 写全部内容。
func variantCategories(all map[fontmerge.Category]bool, v outputVariant) map[fontmerge.Category]bool {
	m := make(map[fontmerge.Category]bool, len(all))
	for c, on := range all {
		if !on {
			continue
		}
		switch v.key {
		case "nf":
			if c == fontmerge.CatNerd {
				m[c] = true
			}
		case "all":
			m[c] = true
		default:
			if c != fontmerge.CatNerd {
				m[c] = true
			}
		}
	}
	return m
}

// variantBaseCategories 返回输出组合保留的基础字体分类。CJK 去掉私有区
// 图标，NF 只保留私有区图标，CJK NF 保留全部；nil 表示不过滤。
func variantBaseCategories(v outputVariant) map[fontmerge.Category]bool {
	switch v.key {
	case "nf":
		return map[fontmerge.Category]bool{fontmerge.CatNerd: true}
	case "cjk":
		m := make(map[fontmerge.Category]bool, len(fontmerge.CategoryList))
		for _, c := range fontmerge.CategoryList {
			if c.Key != fontmerge.CatNerd {
				m[c.Key] = true
			}
		}
		return m
	}
	return nil
}

// baseCategoriesFor 返回某个输出组合下字体1保留的分类。仅字体2的模块
// 还会从字体1中剔除，保证这些模块只出现字体2的字符。
func (a *App) baseCategoriesFor(v outputVariant) map[fontmerge.Category]bool {
	allowed := variantBaseCategories(v)
	hasFont2Only := false
	for i := range a.modules {
		if a.modules[i].font2Only() {
			hasFont2Only = true
			break
		}
	}
	if !hasFont2Only {
		return allowed
	}
	m := make(map[fontmerge.Category]bool, len(fontmerge.CategoryList))
	if allowed == nil {
		for _, c := range fontmerge.CategoryList {
			m[c.Key] = true
		}
	} else {
		for k, on := range allowed {
			m[k] = on
		}
	}
	for i, c := range fontmerge.CategoryList {
		if i < len(a.modules) && a.modules[i].font2Only() {
			delete(m, c.Key)
		}
	}
	return m
}

// PickOutputDir 选择输出文件夹。
func (a *App) PickOutputDir() {
	if a.running {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.win,
			Title:       "选择输出文件夹",
			Directory:   true,
			DefaultPath: a.outputDirOrDefault(),
		})
		if err != nil || len(paths) == 0 {
			return
		}
		dir := paths[0]
		a.dispatch(func() { a.outputDir = dir })
	}()
}

// suggestedDir 返回默认输出文件夹：文档目录下以字体名称命名，并随
// 字体名称输入实时变化。
func (a *App) suggestedDir() string {
	return filepath.Join(defaultOutputDir(), sanitizeFileName(a.effectiveFamily()))
}

// outputDirOrDefault 返回当前输出文件夹，未设置时使用建议路径。
func (a *App) outputDirOrDefault() string {
	if strings.TrimSpace(a.outputDir) != "" {
		return a.outputDir
	}
	return a.suggestedDir()
}

func defaultOutputDir() string {
	home, _ := os.UserHomeDir()
	for _, sub := range []string{"Documents", "文档"} {
		p := filepath.Join(home, sub)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p
		}
	}
	if home != "" {
		return home
	}
	return "."
}

// mergePlan 是一个字型、一种输出组合的合并目标。
type mergePlan struct {
	match   fontmerge.Match
	variant outputVariant
	style   string // 基础字型名
	label   string // 预览与日志用：「CJK · Regular」
	family  string // 该变体写入的字体族名
	path    string
}

// baseLabel 返回基础字体面在槽位中的唯一字型名。
func (a *App) baseLabel(f *fontmerge.Font) string {
	for _, e := range a.base.faces {
		if e.font == f {
			return e.label
		}
	}
	return f.Inspect().StyleLabel()
}

// donorLabel 返回补充字体面在槽位中的唯一字型名。
func (a *App) donorLabel(f *fontmerge.Font) string {
	for _, e := range a.donor.faces {
		if e.font == f {
			return e.label
		}
	}
	return f.Inspect().StyleLabel()
}

// donorByLabel 按展示名找回补充字体面。
func (a *App) donorByLabel(label string) *fontmerge.Font {
	for _, f := range a.donor.mergableFonts() {
		if a.donorLabel(f) == label {
			return f
		}
	}
	return nil
}

// mergePlans 为每组配对、每种输出组合生成输出路径。文件名由
//「字体名 组合名-字型名」组成，同名字型自动追加序号；字体内部族名也按
// 组合区分，避免安装时互相冲突。
func (a *App) mergePlans(dir string) []mergePlan {
	baseFamily := a.effectiveFamily()
	variants := a.mergeVariants()
	plans := make([]mergePlan, 0, len(a.pairs)*len(variants))
	used := make(map[string]bool, cap(plans))
	for _, m := range a.pairs {
		style := a.baseLabel(m.Base)
		for _, v := range variants {
			family := baseFamily + " " + v.label
			ext := m.Base.DefaultOutputFormat().Extension()
			name := sanitizeFileName(family) + "-" + sanitizeFileName(style) + ext
			stem := strings.TrimSuffix(name, ext)
			for n := 2; used[strings.ToLower(name)]; n++ {
				name = fmt.Sprintf("%s-%d%s", stem, n, ext)
			}
			used[strings.ToLower(name)] = true
			plans = append(plans, mergePlan{
				match: m, variant: v, style: style,
				label:  v.label + " · " + style,
				family: family,
				path:   filepath.Join(dir, name),
			})
		}
	}
	return plans
}

// StartMerge 校验参数并开始批量合并。输出文件夹与文件名都自动生成。
func (a *App) StartMerge() {
	if a.running {
		return
	}
	if !a.base.usable() || !a.donor.usable() || len(a.pairs) == 0 {
		a.setMessage("请先选择字体1和字体2", true)
		return
	}
	if a.analyzing {
		a.setMessage("正在分析字体，请稍候", false)
		return
	}
	if a.analysisErr != "" {
		a.setMessage(a.analysisErr, true)
		return
	}
	if a.analysis == nil {
		a.setMessage("正在分析字体，请稍候", false)
		return
	}
	if len(a.mergeVariants()) == 0 {
		a.setMessage("请至少选择一种输出内容", true)
		return
	}
	dir := filepath.Clean(a.outputDirOrDefault())
	plans := a.mergePlans(dir)
	existing := 0
	for _, p := range plans {
		if _, err := os.Stat(p.path); err == nil {
			existing++
		}
	}
	if existing == 0 {
		a.startMerge(dir, plans)
		return
	}
	go func() {
		res, derr := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:  a.win,
			Type:    mygo.MessageWarning,
			Title:   "文件已存在",
			Message: fmt.Sprintf("输出文件夹中已有 %d 个同名文件，是否覆盖？", existing),
			Buttons: []string{"覆盖", "取消"},
		})
		if derr != nil || res.Button != 0 {
			return
		}
		a.dispatch(func() { a.startMerge(dir, plans) })
	}()
}

// startMerge 依次合并每个字型并写出文件。单个字型失败不会中断整批。
func (a *App) startMerge(dir string, plans []mergePlan) {
	if a.running || len(plans) == 0 {
		return
	}
	a.running = true
	a.jobGen++
	gen := a.jobGen
	a.progress = 0
	a.stage = "准备合并"
	a.outputs = nil
	a.mergeErrs = nil
	a.previewStyle = ""
	// 保留样例文字，同时让上一次预览的异步结果失效。
	a.preview = previewState{text: a.preview.text, gen: a.preview.gen + 1}
	a.setMessage("", false)

	selected := a.selectedMap()
	catByVariant := make(map[string]map[fontmerge.Category]bool, len(outputVariants))
	baseCatByVariant := make(map[string]map[fontmerge.Category]bool, len(outputVariants))
	for _, v := range outputVariants {
		catByVariant[v.key] = variantCategories(selected, v)
		baseCatByVariant[v.key] = a.baseCategoriesFor(v)
	}
	override := a.overrideMap()

	go func() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			a.dispatch(func() {
				if gen != a.jobGen {
					return
				}
				a.running = false
				a.setMessage("创建输出文件夹失败："+err.Error(), true)
				a.notify(toastError, "创建输出文件夹失败")
			})
			return
		}
		total := len(plans)
		outputs := make([]mergeOutput, 0, total)
		var errs []string
		for i, plan := range plans {
			lastFrac, lastStage := -1.0, ""
			res, err := fontmerge.Merge(fontmerge.Options{
				Base: plan.match.Base, Donor: plan.match.Donor, Family: plan.family,
				Categories:     catByVariant[plan.variant.key],
				BaseCategories: baseCatByVariant[plan.variant.key],
				Override:       override,
				Progress: func(p fontmerge.Progress) {
					if p.Stage == lastStage && p.Fraction-lastFrac < 0.01 {
						return
					}
					lastFrac, lastStage = p.Fraction, p.Stage
					frac := (float64(i) + p.Fraction) / float64(total)
					stage := p.Stage
					if total > 1 {
						stage = plan.label + " · " + p.Stage
					}
					a.dispatch(func() {
						if gen != a.jobGen || !a.running {
							return
						}
						a.progress = frac
						a.stage = stage
					})
				},
			})
			if err != nil {
				errs = append(errs, plan.label+"："+err.Error())
				continue
			}
			size := int64(len(res.Data))
			if err := os.WriteFile(plan.path, res.Data, 0o644); err != nil {
				errs = append(errs, plan.label+"：写入文件失败 "+err.Error())
				continue
			}
			res.Data = nil // 预览按需从磁盘读取，避免同时保留几十份大字体
			outputs = append(outputs, mergeOutput{
				variant: plan.variant, label: plan.label, style: plan.style,
				family: plan.family, path: plan.path, size: size,
				result: res, base: plan.match.Base,
			})
		}

		a.dispatch(func() {
			if gen != a.jobGen {
				return
			}
			a.running = false
			if len(outputs) > 0 {
				a.progress = 1
				a.stage = "完成"
				a.outputDir = dir
				a.outputs = outputs
				a.mergeErrs = errs
				a.previewStyle = defaultPreviewLabel(outputs)
				a.preview.dirty = true
				a.preview.lastEdit = time.Now()
				a.preview.renderedKey = ""
			}
			switch {
			case len(outputs) == 0:
				a.setMessage("合并失败："+truncate(strings.Join(errs, "；"), 160), true)
				a.notify(toastError, "合并失败")
			case len(errs) > 0:
				a.setMessage(fmt.Sprintf("已生成 %d 个文件，%d 个失败", len(outputs), len(errs)), true)
				a.notify(toastInfo, fmt.Sprintf("已生成 %d 个文件，%d 个失败", len(outputs), len(errs)))
			default:
				a.setMessage("", false)
				a.notify(toastSuccess, fmt.Sprintf("已生成 %d 个文件", len(outputs)))
			}
		})
	}()
}

// outputLabel 返回输出的展示名，兼容只带字型名的旧数据。
func outputLabel(o mergeOutput) string {
	if o.label != "" {
		return o.label
	}
	return o.style
}

// defaultPreviewLabel 优先预览 CJK NF 的 Regular，其次任意 Regular。
func defaultPreviewLabel(outputs []mergeOutput) string {
	for _, o := range outputs {
		if o.variant.key == "all" && strings.EqualFold(o.style, "Regular") {
			return outputLabel(o)
		}
	}
	for _, o := range outputs {
		if strings.EqualFold(o.style, "Regular") {
			return outputLabel(o)
		}
	}
	if len(outputs) > 0 {
		return outputLabel(outputs[0])
	}
	return ""
}

// selectedOutput 返回当前用于预览的输出。
func (a *App) selectedOutput() *mergeOutput {
	if len(a.outputs) == 0 {
		return nil
	}
	for i := range a.outputs {
		if outputLabel(a.outputs[i]) == a.previewStyle {
			return &a.outputs[i]
		}
	}
	return &a.outputs[0]
}

// resultLabels 返回预览输出下拉选项。
func (a *App) resultLabels() []string {
	out := make([]string, 0, len(a.outputs))
	for _, o := range a.outputs {
		out = append(out, outputLabel(o))
	}
	return out
}

// OnPreviewStyleChanged 在切换预览字型后重新生成预览。
func (a *App) OnPreviewStyleChanged() {
	a.preview.renderedKey = ""
	a.preview.dirty = true
	a.preview.lastEdit = time.Time{}
}

// clearResult 丢弃上一次合并结果与预览（字体、范围变化后不再适用）。
func (a *App) clearResult() {
	if a.running {
		return
	}
	a.outputs = nil
	a.mergeErrs = nil
	a.previewStyle = ""
	a.preview.baseBmp = nil
	a.preview.mergedBmp = nil
	a.preview.baseErr = ""
	a.preview.mergedErr = ""
	a.preview.specimenBmp = nil
	a.preview.missing = 0
	a.preview.specimenErr = ""
	a.preview.typeBmp = nil
	a.preview.typeMissing = 0
	a.preview.typeErr = ""
	a.preview.renderedKey = ""
	a.preview.dirty = false
	a.preview.busy = false
	a.preview.gen++ // 丢弃正在生成的旧预览
}

// startPreview 在后台渲染选中字型合并前后的样例图与字形检查图。
func (a *App) startPreview() {
	out := a.selectedOutput()
	if out == nil || a.preview.busy {
		return
	}
	text := strings.TrimSpace(a.preview.text)
	if text == "" {
		return
	}
	key := out.path + "\x00" + text
	if key == a.preview.renderedKey {
		a.preview.dirty = false
		return
	}
	baseFont := out.base
	title := strings.TrimSpace(out.family)
	if title == "" {
		title = a.effectiveFamily()
	}
	a.preview.gen++
	gen := a.preview.gen
	a.preview.busy = true
	go func() {
		baseData, baseErr := baseFont.Standalone()
		var baseImg image.Image
		if baseErr == nil {
			var baseFontParsed *opentype.Font
			baseFontParsed, baseErr = parsePreviewFont(baseData)
			if baseErr == nil {
				baseImg, baseErr = renderSampleWith(baseFontParsed, text, 26)
			}
		}
		mergedData, mergedErr := os.ReadFile(out.path)
		var mergedImg image.Image
		var mergedFont *opentype.Font
		if mergedErr == nil {
			mergedFont, mergedErr = parsePreviewFont(mergedData)
		}
		if mergedErr == nil {
			mergedImg, mergedErr = renderSampleWith(mergedFont, text, 26)
		}
		var specimenImg image.Image
		var missing map[rune]bool
		var specimenErr error
		if mergedFont != nil {
			specimenImg, missing, specimenErr = renderSpecimenWith(mergedFont)
		}
		var typeImg image.Image
		var typeMissing map[rune]bool
		var typeErr error
		if mergedFont != nil {
			typeImg, typeMissing, typeErr = renderTypeSpecimenWith(mergedFont, title)
		}
		a.dispatch(func() {
			if gen != a.preview.gen {
				return
			}
			a.preview.busy = false
			a.preview.dirty = false
			a.preview.renderedKey = key
			a.preview.baseErr, a.preview.mergedErr = "", ""
			a.preview.specimenErr = ""
			a.preview.missing = 0
			a.preview.typeErr = ""
			a.preview.typeMissing = 0
			if baseErr != nil {
				a.preview.baseErr = baseErr.Error()
			} else if baseImg != nil {
				a.preview.baseBmp = ui.NewBitmap(baseImg)
			}
			if mergedErr != nil {
				a.preview.mergedErr = mergedErr.Error()
			} else if mergedImg != nil {
				a.preview.mergedBmp = ui.NewBitmap(mergedImg)
			}
			if specimenErr != nil {
				a.preview.specimenErr = specimenErr.Error()
			} else if specimenImg != nil {
				a.preview.specimenBmp = ui.NewBitmap(specimenImg)
				a.preview.missing = len(missing)
			}
			if typeErr != nil {
				a.preview.typeErr = typeErr.Error()
			} else if typeImg != nil {
				a.preview.typeBmp = ui.NewBitmap(typeImg)
				a.preview.typeMissing = len(typeMissing)
			}
		})
	}()
}

// maybePreview 由视图每帧调用：样例文字停止输入 300ms 后再渲染。
func (a *App) maybePreview(c *ui.Context) {
	if len(a.outputs) == 0 || a.preview.busy {
		return
	}
	text := strings.TrimSpace(a.preview.text)
	if text == "" {
		return
	}
	out := a.selectedOutput()
	if out == nil {
		return
	}
	key := out.path + "\x00" + text
	if key == a.preview.renderedKey {
		return
	}
	wait := 300*time.Millisecond - time.Since(a.preview.lastEdit)
	if wait > 0 {
		c.After(wait)
		return
	}
	a.startPreview()
}

// OnSampleChanged 在样例文字变化后启动防抖计时。
func (a *App) OnSampleChanged() {
	a.preview.lastEdit = time.Now()
	a.preview.dirty = true
}

// RevealOutput 在文件管理器中选中第一个输出文件。
func (a *App) RevealOutput() {
	var cmd *exec.Cmd
	switch {
	case len(a.outputs) > 0:
		path := a.outputs[0].path
		switch runtime.GOOS {
		case "windows":
			cmd = exec.Command("explorer.exe", "/select,", path)
		case "darwin":
			cmd = exec.Command("open", "-R", path)
		default:
			cmd = exec.Command("xdg-open", filepath.Dir(path))
		}
	case a.outputDir != "":
		switch runtime.GOOS {
		case "windows":
			cmd = exec.Command("explorer.exe", a.outputDir)
		case "darwin":
			cmd = exec.Command("open", a.outputDir)
		default:
			cmd = exec.Command("xdg-open", a.outputDir)
		}
	default:
		return
	}
	if err := cmd.Start(); err != nil {
		a.notify(toastError, "无法打开文件位置")
	}
}

// --- 状态辅助 ---

func (a *App) setMessage(msg string, failed bool) {
	a.message = msg
	a.failed = failed
}

// notify 排队一条轻提示，视图每帧取走显示。
func (a *App) notify(kind toastKind, text string) {
	a.toasts = append(a.toasts, toastMsg{kind: kind, text: text})
}

func (a *App) takeToasts() []toastMsg {
	if len(a.toasts) == 0 {
		return nil
	}
	t := a.toasts
	a.toasts = nil
	return t
}

// Running 表示是否正在合并。
func (a *App) Running() bool { return a.running }

// Progress 返回 0-1 的合并进度。
func (a *App) Progress() float64 { return a.progress }

// StatusText 是底部状态栏文本。
func (a *App) StatusText() string {
	switch {
	case a.running:
		if a.stage == "" {
			return "正在合并…"
		}
		return a.stage + "…"
	case a.message != "":
		return a.message
	default:
		return ""
	}
}

// Failed 表示上一条状态是否为错误。
func (a *App) Failed() bool { return a.failed }

func sanitizeFileName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('-')
		case '\n', '\r', '\t':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return "merged-font"
	}
	return out
}

func truncate(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}
