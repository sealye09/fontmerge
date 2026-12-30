package fontmerge

import "errors"

// outlineReader 读取单个字形的轮廓，屏蔽 TrueType glyf 与 CFF 的差异。
type outlineReader interface {
	contours(gid int) (Contours, error)
}

// newOutlineReader 按字体轮廓类型选择读取器。TrueType 优先，其次 CFF；
// CFF2 属于可变字体范畴，暂不转换。
func newOutlineReader(f *Font) (outlineReader, error) {
	switch f.outline() {
	case outlineTrueType:
		return newGlyphReader(f)
	case outlineCFF:
		return newCFFReader(f)
	default:
		return nil, errors.New("未找到 glyf/loca 或 CFF 轮廓表，无法读取字形")
	}
}

// OutputFormat 是合并输出的轮廓格式。
type OutputFormat int

const (
	// FormatAuto 跟随字体1的轮廓类型：CFF 字体输出 OTF，其余输出 TTF。
	FormatAuto OutputFormat = iota
	// FormatTrueType 输出 glyf/loca 轮廓（TTF）。
	FormatTrueType
	// FormatCFF 输出 CFF 轮廓（OTF）。
	FormatCFF
)

// Extension 返回该格式对应的文件扩展名。
func (f OutputFormat) Extension() string {
	if f == FormatCFF {
		return ".otf"
	}
	return ".ttf"
}

// DefaultOutputFormat 返回以该字体为基础字体时的默认输出格式。
func (f *Font) DefaultOutputFormat() OutputFormat {
	if f.outline() == outlineCFF {
		return FormatCFF
	}
	return FormatTrueType
}
