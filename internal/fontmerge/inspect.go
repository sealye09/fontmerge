package fontmerge

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Info 是字体面用于展示的元数据。
type Info struct {
	Family      string
	Subfamily   string
	FullName    string
	PostScript  string
	Version     string
	Path        string
	FaceIndex   int
	FaceCount   int
	FileSize    int64
	UnitsPerEm  int
	NumGlyphs   int
	CharCount   int
	Outline     string
	WeightClass int
	WidthClass  int
	Italic      bool
	FixedPitch  bool
	HasColor    bool
	Variable    bool
	Mergable    bool
	Problem     string // 不可合并时的原因
}

// Inspect 读取字体的元数据；解析失败的字体也能得到部分信息。
func (f *Font) Inspect() Info {
	info := Info{
		Path:      f.filePath,
		FaceIndex: f.faceIndex,
		FaceCount: f.faceCount,
		FileSize:  f.fileSize,
		Outline:   string(f.outline()),
	}
	names := f.names()
	info.Family = names.family
	info.Subfamily = names.subfamily
	if info.Subfamily == "" {
		info.Subfamily = "Regular"
	}
	info.FullName = names.fullName
	info.PostScript = names.postScript
	info.Version = names.version

	if h, err := f.head(); err == nil {
		info.UnitsPerEm = int(h.unitsPerEm)
	}
	if n, err := f.numGlyphs(); err == nil {
		info.NumGlyphs = n
	}
	if m, err := f.parseCmap(); err == nil {
		info.CharCount = len(m)
	}
	if os2 := f.Table("OS/2"); len(os2) >= 8 {
		info.WeightClass = int(readU16(os2, 4))
		info.WidthClass = int(readU16(os2, 6))
		if len(os2) >= 64 {
			fsSelection := readU16(os2, 62)
			info.Italic = fsSelection&0x0001 != 0 || fsSelection&0x0200 != 0
		}
	}
	if !info.Italic {
		if h, err := f.head(); err == nil {
			info.Italic = h.macStyle&0x0002 != 0
		}
	}
	// post.italicAngle 是字体文件内部最直接的倾斜证据：补丁字体或旧字体
	// 经常漏写 OS/2 的 Italic 位，但斜体轮廓的倾斜角不会为 0。
	if post := f.Table("post"); len(post) >= 8 {
		if int32(readU32(post, 4)) != 0 {
			info.Italic = true
		}
		if len(post) >= 16 {
			info.FixedPitch = readU32(post, 12) != 0
		}
	}
	if !info.Italic {
		for _, s := range []string{info.Subfamily, info.FullName, info.PostScript} {
			if textHasItalic(s) {
				info.Italic = true
				break
			}
		}
	}
	info.HasColor = f.Has("COLR") || f.Has("CBDT") || f.Has("sbix") || (f.Has("SVG ") && !f.Has("glyf"))
	info.Variable = f.Has("fvar") || f.Has("gvar") || f.Has("CFF2")

	switch {
	case f.Has("CFF2"):
		info.Problem = "暂不支持 CFF2 轮廓（可变字体），请使用 CFF 或 TrueType 字体"
	case info.Variable:
		info.Problem = "暂不支持可变字体（fvar/gvar），请使用静态实例"
	case f.outline() != outlineTrueType && f.outline() != outlineCFF:
		info.Problem = "未找到 glyf/loca 或 CFF 轮廓表，无法合并"
	default:
		if _, err := f.head(); err != nil {
			info.Problem = err.Error()
		} else if _, err := f.hhea(); err != nil {
			info.Problem = err.Error()
		} else if _, _, err := f.metrics(); err != nil {
			info.Problem = err.Error()
		} else if _, err := newOutlineReader(f); err != nil {
			info.Problem = err.Error()
		} else if _, err := f.parseCmap(); err != nil {
			info.Problem = err.Error()
		}
	}
	info.Mergable = info.Problem == ""
	return info
}

// Category 是补充字符的归类，用于让用户按用途勾选。
type Category string

const (
	CatLatin     Category = "latin"
	CatCJK       Category = "cjk"
	CatKana      Category = "kana"
	CatHangul    Category = "hangul"
	CatGreekCyr  Category = "greek-cyrillic"
	CatFullWidth Category = "fullwidth"
	CatHalfWidth Category = "halfwidth"
	CatNerd      Category = "private-use"
	CatOther     Category = "other"
)

// CategoryInfo 是分类的展示信息。
type CategoryInfo struct {
	Key    Category
	Name   string
	Detail string
}

// CategoryList 按界面展示顺序列出全部分类。
var CategoryList = []CategoryInfo{
	{CatLatin, "西文", "拉丁字母与数字"},
	{CatCJK, "CJK 汉字", "中日韩统一表意文字及扩展区"},
	{CatKana, "日文假名", "平假名、片假名与半角假名"},
	{CatHangul, "韩文", "谚文音节、字母与兼容字母"},
	{CatGreekCyr, "希腊 / 西里尔", "希腊字母与西里尔字母"},
	{CatFullWidth, "全角字符", "CJK 标点、全角字母数字与全角符号"},
	{CatHalfWidth, "半角字符", "ASCII、Latin-1 与通用标点"},
	{CatNerd, "私有区图标", "Nerd Fonts 与其它私有区符号"},
	{CatOther, "其它字符", "数学、货币、表情等"},
}

type cpRange struct{ lo, hi rune }

var categoryRanges = map[Category][]cpRange{
	CatLatin: {
		{0x0020, 0x0020}, // 空格
		{0x0030, 0x0039}, // 数字
		{0x0041, 0x005A}, // 大写字母
		{0x0061, 0x007A}, // 小写字母
		{0x00C0, 0x024F}, // 拉丁字母扩展 A/B
		{0x0250, 0x02AF}, // 国际音标扩展
		{0x1E00, 0x1EFF}, // 拉丁扩展附加
		{0x2C60, 0x2C7F}, // 拉丁扩展-C
		{0xA720, 0xA7FF}, // 拉丁扩展-D
	},
	CatCJK: {
		{0x2E80, 0x2EFF}, {0x2F00, 0x2FDF}, {0x3005, 0x3005}, {0x3007, 0x3007},
		{0x3400, 0x4DBF}, {0x4E00, 0x9FFF}, {0xF900, 0xFAFF},
		{0x20000, 0x2A6DF}, {0x2A700, 0x2EBEF}, {0x2F800, 0x2FA1F}, {0x30000, 0x323AF},
	},
	CatKana: {
		{0x3040, 0x309F}, {0x30A0, 0x30FF}, {0x31F0, 0x31FF}, {0xFF66, 0xFF9F},
		{0x1B000, 0x1B16F},
	},
	CatHangul: {
		{0x1100, 0x11FF}, {0x3130, 0x318F}, {0xA960, 0xA97F}, {0xAC00, 0xD7AF},
		{0xFFA0, 0xFFDC},
	},
	CatGreekCyr: {
		{0x0370, 0x03FF}, {0x1F00, 0x1FFF}, {0x0400, 0x052F}, {0x1C80, 0x1C8F},
		{0x2DE0, 0x2DFF}, {0xA640, 0xA69F},
	},
	CatFullWidth: {
		{0x3000, 0x303F}, // CJK 符号和标点
		{0xFE10, 0xFE1F}, // 竖排形式
		{0xFE30, 0xFE4F}, // CJK 兼容形式
		{0xFE50, 0xFE6F}, // 小写变体形式
		{0xFF01, 0xFF60}, // 全角 ASCII、全角字母数字
		{0xFFE0, 0xFFEE}, // 全角符号变体
	},
	CatHalfWidth: {
		{0x0021, 0x002F}, // ! " # $ % & ' ( ) * + , - . /
		{0x003A, 0x0040}, // : ; < = > ? @
		{0x005B, 0x0060}, // [ \ ] ^ _ `
		{0x007B, 0x007E}, // { | } ~
		{0x00A0, 0x00BF}, // Latin-1 标点与符号
		{0x2000, 0x206F}, // 通用标点
		{0x2E00, 0x2E7F}, // 补充标点
	},
}

// CategoryOf 返回码位所属的补充分类；显式排除的码位返回空串。
func CategoryOf(cp rune) Category {
	if isPrivateUse(cp) {
		return CatNerd
	}
	if !mergeCandidate(cp) {
		return ""
	}
	if cp >= 0xFF66 && cp <= 0xFF9F { // 半角片假名优先归入假名
		return CatKana
	}
	for _, cat := range []Category{CatLatin, CatCJK, CatKana, CatHangul, CatGreekCyr, CatFullWidth, CatHalfWidth} {
		for _, r := range categoryRanges[cat] {
			if cp >= r.lo && cp <= r.hi {
				return cat
			}
		}
	}
	return CatOther
}

// isPrivateUse 判断码位是否在私有区。Nerd Fonts 的图标都放在这里，
// 因此单独成类，默认不勾选，避免无意中导入大量符号。
func isPrivateUse(cp rune) bool {
	return cp >= 0xE000 && cp <= 0xF8FF ||
		cp >= 0xF0000 && cp <= 0xFFFFD ||
		cp >= 0x100000 && cp <= 0x10FFFD
}

// mergeCandidate 排除控制符、代理、非字符与变体选择符。私有区由
// CategoryOf 单独归入 CatNerd，不在这里排除。
func mergeCandidate(cp rune) bool {
	if cp < 0x20 || cp > 0x10FFFF {
		return false
	}
	if cp >= 0x7F && cp <= 0x9F {
		return false
	}
	if cp >= 0xD800 && cp <= 0xDFFF {
		return false
	}
	if cp >= 0xFE00 && cp <= 0xFE0F || cp >= 0xE0100 && cp <= 0xE01EF {
		return false
	}
	if cp&0xFFFE == 0xFFFE || (cp >= 0xFDD0 && cp <= 0xFDEF) { // 非字符
		return false
	}
	if cp == 0xFEFF || cp == 0x200B || cp == 0x200C || cp == 0x200D || cp == 0x2060 {
		return false
	}
	if unicode.Is(unicode.Cf, cp) { // 格式控制字符
		return false
	}
	return true
}

// validCodepoint 用于 cmap 输出：允许基础字体已有的私有区等映射。
func validCodepoint(cp rune) bool {
	if cp < 0 || cp > 0x10FFFF {
		return false
	}
	if cp >= 0xD800 && cp <= 0xDFFF {
		return false
	}
	return true
}

// CategoryStat 是一个分类在两个字体中的字符统计。
type CategoryStat struct {
	Info      CategoryInfo
	Available int // 字体1缺失、字体2可提供
	Base      int // 字体1已有的同分类字符
	Donor     int // 字体2同分类字符总数（含与字体1重叠的部分）
}

// Shared 返回两个字体都有的同分类字符数。
func (c CategoryStat) Shared() int { return c.Donor - c.Available }

// Analysis 描述两个字体能合并出的内容。
type Analysis struct {
	Base       Info
	Donor      Info
	BaseChars  int
	DonorChars int
	Missing    int // 字体2中字体1缺少、且可合并的字符总数
	Categories []CategoryStat
	Warnings   []string
}

// Analyze 统计字体2可以为字体1补上多少字符。
func Analyze(base, donor *Font) (*Analysis, error) {
	bi, di := base.Inspect(), donor.Inspect()
	if !bi.Mergable {
		return nil, fmt.Errorf("字体1不可用：%s", bi.Problem)
	}
	if !di.Mergable {
		return nil, fmt.Errorf("字体2不可用：%s", di.Problem)
	}
	baseMap, err := base.parseCmap()
	if err != nil {
		return nil, fmt.Errorf("读取字体1字符表失败: %w", err)
	}
	donorMap, err := donor.parseCmap()
	if err != nil {
		return nil, fmt.Errorf("读取字体2字符表失败: %w", err)
	}
	counts := make(map[Category]int, len(CategoryList))
	baseCounts := make(map[Category]int, len(CategoryList))
	donorCounts := make(map[Category]int, len(CategoryList))
	mixed := 0
	for cp, gid := range donorMap {
		if gid == 0 {
			continue
		}
		cat := CategoryOf(cp)
		if cat == "" {
			continue
		}
		donorCounts[cat]++
		if bg, ok := baseMap[cp]; ok && bg != 0 {
			continue
		}
		counts[cat]++
		mixed++
	}
	for cp, gid := range baseMap {
		if gid == 0 {
			continue
		}
		if cat := CategoryOf(cp); cat != "" {
			baseCounts[cat]++
		}
	}
	a := &Analysis{Base: bi, Donor: di, BaseChars: len(baseMap), DonorChars: len(donorMap),
		Missing: mixed}
	for _, c := range CategoryList {
		a.Categories = append(a.Categories, CategoryStat{
			Info:      c,
			Available: counts[c.Key],
			Base:      baseCounts[c.Key],
			Donor:     donorCounts[c.Key],
		})
	}
	if di.HasColor {
		a.Warnings = append(a.Warnings, "字体2包含彩色字形；合并后只保留单色轮廓。")
	}
	if bi.UnitsPerEm != di.UnitsPerEm && bi.UnitsPerEm > 0 && di.UnitsPerEm > 0 {
		a.Warnings = append(a.Warnings, fmt.Sprintf("两个字体每 em 的单位数不同（%d / %d），字体2的字形会等比缩放。",
			bi.UnitsPerEm, di.UnitsPerEm))
	}
	if bi.NumGlyphs+mixed > 65535 {
		a.Warnings = append(a.Warnings, "合并后的字形总数可能超过 TrueType 上限（65535），部分字符将被跳过。")
	}
	return a, nil
}

// Summary 返回一组分类中可用字符数之和。
func (a *Analysis) Summary(selected map[Category]bool) int {
	n := 0
	for _, c := range a.Categories {
		if selected[c.Info.Key] {
			n += c.Available
		}
	}
	return n
}

// DefaultCategories 返回默认勾选：除「私有区图标」和「其它字符」外全部启用。
func DefaultCategories() map[Category]bool {
	m := make(map[Category]bool, len(CategoryList))
	for _, c := range CategoryList {
		m[c.Key] = c.Key != CatOther && c.Key != CatNerd
	}
	return m
}

// SortedCategoryNames 返回分类展示名，便于测试与日志。
func SortedCategoryNames() []string {
	var out []string
	for _, c := range CategoryList {
		out = append(out, c.Name)
	}
	sort.Strings(out)
	return out
}

func readU16(b []byte, off int) uint16 {
	if off+2 > len(b) {
		return 0
	}
	return uint16(b[off])<<8 | uint16(b[off+1])
}

func readU32(b []byte, off int) uint32 {
	if off+4 > len(b) {
		return 0
	}
	return uint32(b[off])<<24 | uint32(b[off+1])<<16 | uint32(b[off+2])<<8 | uint32(b[off+3])
}

// SuggestFamily 生成默认输出字体名。
func SuggestFamily(base, donor string) string {
	base = strings.TrimSpace(base)
	donor = strings.TrimSpace(donor)
	if base == "" {
		base = "Base"
	}
	if donor == "" {
		return base + " Merged"
	}
	return base + " + " + donor
}
