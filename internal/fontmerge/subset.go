package fontmerge

import (
	"encoding/binary"
	"errors"
)

// SubsetOptions 是提取字符子集的参数。
type SubsetOptions struct {
	Source     *Font
	Family     string
	Categories map[Category]bool
	// Format 指定输出轮廓格式；FormatAuto 跟随源字体。
	Format   OutputFormat
	Progress func(Progress)
}

// Subset 从字体中提取指定分类的字符，生成只含这些字符的独立字体。
// 输出沿用源字体的 em 尺寸、垂直度量与 OS/2 信息，并保留 U+0020 作为
// 空字形，方便只含 CJK 的字体也能正常参与排版。
func Subset(opts SubsetOptions) (*Result, error) {
	src := opts.Source
	if src == nil {
		return nil, errors.New("请先选择字体")
	}
	info := src.Inspect()
	if !info.Mergable {
		return nil, errors.New("字体不可用：" + info.Problem)
	}
	base, err := subsetBase(src)
	if err != nil {
		return nil, err
	}
	family := opts.Family
	if family == "" {
		family = info.Family + " CJK"
	}
	format := opts.Format
	if format == FormatAuto {
		format = src.DefaultOutputFormat()
	}
	res, err := Merge(Options{
		Base:       base,
		Donor:      src,
		Family:     family,
		Categories: opts.Categories,
		Format:     format,
		Progress:   opts.Progress,
	})
	if err != nil {
		return nil, err
	}
	res.Base = info
	return res, nil
}

// subsetBase 构造一个只含 .notdef 与空格的最小字体，作为 Merge 的基础
// 字体，从而复用字形复制、表重建与命名逻辑。head/hhea/maxp/OS/2/name
// 沿用源字体，保持垂直度量与字体元数据一致。
func subsetBase(src *Font) (*Font, error) {
	head := append([]byte(nil), src.Table("head")...)
	if len(head) < 54 {
		return nil, errors.New("head 表不完整")
	}
	for i := 36; i < 44; i++ { // 包围盒由合并过程重算
		head[i] = 0
	}
	binary.BigEndian.PutUint16(head[50:], 1) // 长格式 loca

	hhea := append([]byte(nil), src.Table("hhea")...)
	if len(hhea) < 36 {
		return nil, errors.New("hhea 表不完整")
	}
	binary.BigEndian.PutUint16(hhea[34:], 2)

	maxp := append([]byte(nil), src.Table("maxp")...)
	if len(maxp) < 6 {
		return nil, errors.New("maxp 表不完整")
	}
	if len(maxp) < 32 {
		// CFF 字体的 maxp 是 0.5 版；作为 TrueType 基础字体时必须补全。
		tt := make([]byte, 32)
		binary.BigEndian.PutUint32(tt[0:], 0x00010000)
		binary.BigEndian.PutUint16(tt[12:], 1) // maxZones
		maxp = tt
	}
	binary.BigEndian.PutUint16(maxp[4:], 2)

	spaceAdv := uint16(src.Inspect().UnitsPerEm / 4)
	if donorMap, err := src.parseCmap(); err == nil {
		if adv, _, err := src.metrics(); err == nil {
			if gid := donorMap[0x20]; gid != 0 && int(gid) < len(adv) {
				spaceAdv = adv[gid]
			}
		}
	}
	hmtx := make([]byte, 8)
	binary.BigEndian.PutUint16(hmtx[4:], spaceAdv)

	tables := []outTable{
		{"head", head},
		{"hhea", hhea},
		{"maxp", maxp},
		{"hmtx", hmtx},
		{"loca", make([]byte, 3*4)},
		{"glyf", nil},
		{"cmap", buildCmap(Cmap{0x20: 1})},
		{"name", src.Table("name")},
		{"post", src.Table("post")},
		{"OS/2", src.Table("OS/2")},
	}
	data, err := buildSFNT(tables)
	if err != nil {
		return nil, err
	}
	faces, err := ParseFile(data)
	if err != nil {
		return nil, err
	}
	if len(faces) == 0 {
		return nil, errors.New("无法构造子集基础字体")
	}
	return faces[0], nil
}
