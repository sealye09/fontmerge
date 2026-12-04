package fontmerge

import (
	"path/filepath"
	"sort"
	"strings"
)

// Style 描述字体面的字重、字宽与倾斜，是自动配对不同字型的依据。
type Style struct {
	Weight int // OS/2 usWeightClass；缺失时从名称推断
	Width  int // OS/2 usWidthClass；缺失时从名称推断
	Italic bool
}

// Style 返回字体面的样式特征。很多旧字体与补丁字体把 OS/2 的
// usWeightClass/usWidthClass 留成默认的 400/5，真实字重只写在名称里；
// 因此当 OS/2 是默认值而名称给出更具体的值时，采用名称。名称缺失时再
// 回退到完整名称、族名、PostScript 名与文件名中的样式词。
func (i Info) Style() Style {
	weight := i.WeightClass
	if w, ok := firstWeight(i.styleTexts()...); ok {
		if weight < 100 || weight > 1000 || weight == 400 && w != 400 {
			weight = w
		}
	}
	if weight < 100 || weight > 1000 {
		weight = 400
	}
	width := i.WidthClass
	if w, ok := firstWidth(i.styleTexts()...); ok {
		if width < 1 || width > 9 || width == 5 && w != 5 {
			width = w
		}
	}
	if width < 1 || width > 9 {
		width = 5
	}
	italic := i.Italic
	if !italic {
		for _, s := range i.styleTexts() {
			if textHasItalic(s) {
				italic = true
				break
			}
		}
	}
	return Style{Weight: weight, Width: width, Italic: italic}
}

// styleTexts 返回可用于推断样式的名称，越靠前越可靠。族名（name ID 16/1）
// 也常携带字重，例如「Noto Sans SC Thin」+ Regular 字型名。
func (i Info) styleTexts() []string {
	return []string{i.Subfamily, i.FullName, i.Family, i.PostScript, pathStem(i.Path)}
}

func pathStem(p string) string {
	if p == "" {
		return ""
	}
	base := filepath.Base(p)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func firstWeight(texts ...string) (int, bool) {
	for _, s := range texts {
		if w, ok := weightFromText(s); ok {
			return w, true
		}
	}
	return 0, false
}

func firstWidth(texts ...string) (int, bool) {
	for _, s := range texts {
		if w, ok := widthFromText(s); ok {
			return w, true
		}
	}
	return 0, false
}

// Less 按字重、字宽、倾斜排序，正常体排在斜体前。
func (s Style) Less(o Style) bool {
	if s.Weight != o.Weight {
		return s.Weight < o.Weight
	}
	if s.Width != o.Width {
		return s.Width < o.Width
	}
	return !s.Italic && o.Italic
}

// StyleFaces 按样式去重并按字重排序。用户一次可以选中同一字体的多个
// 字型文件，TTC 里字重相同的变体（例如微软雅黑的 UI 版本）只保留第一个。
// 同一字重有多个名称时（Normal/Regular、Demibold/SemiBold），保留更通用的
// 写法，避免「Regular」被文件顺序靠前的「Normal」顶掉。
func StyleFaces(faces []*Font) []*Font {
	type item struct {
		font  *Font
		style Style
		pref  int
	}
	items := make([]item, 0, len(faces))
	index := make(map[Style]int, len(faces))
	for _, f := range faces {
		info := f.Inspect()
		st := info.Style()
		pref := styleNamePreference(info.StyleLabel())
		if i, ok := index[st]; ok {
			if pref < items[i].pref {
				items[i] = item{f, st, pref}
			}
			continue
		}
		index[st] = len(items)
		items = append(items, item{f, st, pref})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].style.Less(items[j].style) })
	out := make([]*Font, len(items))
	for i, it := range items {
		out[i] = it.font
	}
	return out
}

// styleNamePreference 越小越优先。同一组字重/字宽/倾斜有多个写法时，
// 优先保留标准名称。这里不做 General 同义词折叠，否则 Normal 会和
// Regular 得到同样的优先级。
func styleNamePreference(label string) int {
	s := strings.ToLower(strings.TrimSpace(label))
	s = strings.NewReplacer(" ", "", "-", "", "_", "").Replace(s)
	switch s {
	case "regular", "italic", "oblique", "bold", "bolditalic", "boldoblique":
		return 0
	case "thin", "extralight", "light", "semilight", "medium", "semibold",
		"extrabold", "black":
		return 1
	case "normal", "book", "roman", "demibold", "demilight", "ultralight",
		"ultrabold", "heavy":
		return 2
	default:
		return 1
	}
}

// Match 是一个基础字型与补充字型的配对。
type Match struct {
	Base, Donor         *Font
	BaseInfo, DonorInfo Info
	Score               int
}

// MatchStyles 为每个基础字型挑选样式最接近的补充字型。补充字型可以被
// 多个基础字型复用，例如所有字重的中文都来自微软雅黑 Regular。
func MatchStyles(bases, donors []*Font) []Match {
	donorInfos := make([]Info, len(donors))
	for i, d := range donors {
		donorInfos[i] = d.Inspect()
	}
	matches := make([]Match, 0, len(bases))
	for _, base := range bases {
		baseInfo := base.Inspect()
		if !baseInfo.Mergable {
			continue
		}
		best, bestScore := -1, 0
		for i := range donors {
			if !donorInfos[i].Mergable {
				continue
			}
			score := styleScore(baseInfo, donorInfos[i])
			if best < 0 || score < bestScore {
				best, bestScore = i, score
			}
		}
		if best < 0 {
			continue
		}
		matches = append(matches, Match{
			Base: base, Donor: donors[best],
			BaseInfo: baseInfo, DonorInfo: donorInfos[best],
			Score: bestScore,
		})
	}
	return matches
}

// styleScore 越小越接近。倾斜不匹配的代价低于字重差异：中文补充字体
// 通常没有斜体，斜体基础字型仍应优先取得对应字重。
func styleScore(a, b Info) int {
	as, bs := a.Style(), b.Style()
	score := absInt(matchWeight(a)-matchWeight(b))*10 + absInt(as.Width-bs.Width)*20
	if as.Italic != bs.Italic {
		score += 500
	}
	if sameStyleName(a.Subfamily, b.Subfamily) {
		score -= 15
	}
	return score
}

// matchWeight 返回用于跨字体配对的字重。字型名明确写了字重时以名称为准，
// 避免不同厂商的 OS/2 字重刻度不一致：Maple Mono 把 Thin 记为 250、
// ExtraLight 记为 275，若直接比较 OS/2 值，ExtraLight 会被配到 Thin。
func matchWeight(i Info) int {
	if w, ok := weightFromText(i.Subfamily); ok {
		return w
	}
	return i.Style().Weight
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func normalizeStyleName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(" ", "", "-", "", "_", "").Replace(s)
	if s == "" || s == "normal" || s == "book" {
		return "regular"
	}
	return s
}

func sameStyleName(a, b string) bool {
	return normalizeStyleName(a) == normalizeStyleName(b)
}

func weightFromText(name string) (int, bool) {
	if strings.TrimSpace(name) == "" {
		return 0, false
	}
	n := normalizeStyleName(name)
	switch {
	case strings.Contains(n, "thin") || strings.Contains(n, "hairline"):
		return 100, true
	case strings.Contains(n, "extralight") || strings.Contains(n, "ultralight"):
		return 200, true
	case strings.Contains(n, "semilight") || strings.Contains(n, "demilight"):
		return 350, true
	case strings.Contains(n, "light"):
		return 300, true
	case strings.Contains(n, "medium"):
		return 500, true
	case strings.Contains(n, "semibold") || strings.Contains(n, "demibold"):
		return 600, true
	case strings.Contains(n, "extrabold") || strings.Contains(n, "ultrabold"):
		return 800, true
	case strings.Contains(n, "black") || strings.Contains(n, "heavy"):
		return 900, true
	case strings.Contains(n, "bold"):
		return 700, true
	default:
		return 0, false
	}
}

func widthFromText(name string) (int, bool) {
	if strings.TrimSpace(name) == "" {
		return 0, false
	}
	n := normalizeStyleName(name)
	switch {
	case strings.Contains(n, "ultracondensed"):
		return 1, true
	case strings.Contains(n, "extracondensed"):
		return 2, true
	case strings.Contains(n, "semicondensed"):
		return 4, true
	case strings.Contains(n, "condensed"):
		return 3, true
	case strings.Contains(n, "semiexpanded"):
		return 6, true
	case strings.Contains(n, "extraexpanded"):
		return 8, true
	case strings.Contains(n, "ultraexpanded"):
		return 9, true
	case strings.Contains(n, "expanded"):
		return 7, true
	default:
		return 0, false
	}
}

func textHasItalic(name string) bool {
	n := normalizeStyleName(name)
	return strings.Contains(n, "italic") || strings.Contains(n, "oblique")
}

// StyleLabel 返回字体面的展示名称。名称表只有通用的 Regular 时，用
// 字重与倾斜信息还原可读名称，这对 Nerd Font 等补丁字体尤其重要。名称表
// 只写了字重（例如 Thin）而其它来源表明是斜体时，补上 Italic，避免
// Thin Italic 被显示成 Thin。
func (i Info) StyleLabel() string {
	sub := strings.TrimSpace(i.Subfamily)
	st := i.Style()
	if sub == "" || isGenericStyleName(sub) {
		if st.Weight == 400 && st.Width == 5 && !st.Italic {
			if sub != "" {
				return sub
			}
			return "Regular"
		}
		return styleName(st)
	}
	if st.Italic && !textHasItalic(sub) {
		return canonicalStyleText(sub) + " Italic"
	}
	return canonicalStyleText(sub)
}

// styleWordLabels 统一常见样式词的写法，让不同字体的展示名一致
// （例如 MiSans 的 Semibold 与 JetBrains 的 SemiBold）。
var styleWordLabels = map[string]string{
	"thin": "Thin", "extralight": "ExtraLight", "ultralight": "UltraLight",
	"light": "Light", "semilight": "SemiLight", "demilight": "DemiLight",
	"medium": "Medium", "semibold": "SemiBold", "demibold": "DemiBold",
	"bold": "Bold", "extrabold": "ExtraBold", "ultrabold": "UltraBold",
	"black": "Black", "heavy": "Heavy", "extrablack": "ExtraBlack",
	"ultracondensed": "UltraCondensed", "extracondensed": "ExtraCondensed",
	"condensed": "Condensed", "semicondensed": "SemiCondensed",
	"semiexpanded": "SemiExpanded", "expanded": "Expanded",
	"extraexpanded": "ExtraExpanded", "ultraexpanded": "UltraExpanded",
	"italic": "Italic", "oblique": "Oblique",
}

func canonicalStyleText(s string) string {
	fields := strings.Fields(s)
	for i, f := range fields {
		if canonical, ok := styleWordLabels[strings.ToLower(f)]; ok {
			fields[i] = canonical
		}
	}
	return strings.Join(fields, " ")
}

// isGenericStyleName 判断字型名是否只是「普通」的同义词，不含任何样式信息。
func isGenericStyleName(s string) bool {
	switch normalizeStyleName(s) {
	case "regular", "normal", "book", "roman", "":
		return true
	}
	return false
}

var weightLabels = map[int]string{
	100: "Thin", 200: "ExtraLight", 300: "Light", 350: "SemiLight",
	400: "Regular", 500: "Medium", 600: "SemiBold", 700: "Bold",
	800: "ExtraBold", 900: "Black", 950: "ExtraBlack",
}

var widthLabels = map[int]string{
	1: "UltraCondensed", 2: "ExtraCondensed", 3: "Condensed", 4: "SemiCondensed",
	6: "SemiExpanded", 7: "Expanded", 8: "ExtraExpanded", 9: "UltraExpanded",
}

// styleName 把样式特征还原为常见字型名，例如 "Condensed Light Italic"。
// 非标准字重取最接近的标准名称，保证任何组合都有可读名称。
func styleName(s Style) string {
	var parts []string
	if w := widthLabels[s.Width]; w != "" {
		parts = append(parts, w)
	}
	if w := weightLabel(s.Weight); w != "" && s.Weight != 400 {
		parts = append(parts, w)
	}
	if s.Italic {
		parts = append(parts, "Italic")
	}
	if len(parts) == 0 {
		return "Regular"
	}
	return strings.Join(parts, " ")
}

// weightLabel 返回字重的标准名称；非标准值取最接近的一档。
func weightLabel(weight int) string {
	if name := weightLabels[weight]; name != "" {
		return name
	}
	if weight < 100 || weight > 1000 {
		return ""
	}
	best, bestDist := 0, 0
	for w := range weightLabels {
		dist := absInt(w - weight)
		if bestDist == 0 || dist < bestDist || dist == bestDist && w < best {
			best, bestDist = w, dist
		}
	}
	return weightLabels[best]
}
