package fontmerge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
)

type nameRecord struct {
	platformID uint16
	encodingID uint16
	languageID uint16
	nameID     uint16
	length     uint16
	offset     uint16
}

// parseNameTable 解析 name 表，返回记录与字符串存储区。
func parseNameTable(b []byte) ([]nameRecord, []byte, error) {
	if len(b) < 6 {
		return nil, nil, errors.New("name 表缺失或不完整")
	}
	count := int(binary.BigEndian.Uint16(b[2:]))
	strOff := int(binary.BigEndian.Uint16(b[4:]))
	if 6+count*12 > len(b) || strOff > len(b) {
		return nil, nil, errors.New("name 表记录被截断")
	}
	recs := make([]nameRecord, 0, count)
	for i := 0; i < count; i++ {
		p := 6 + i*12
		rec := nameRecord{
			platformID: binary.BigEndian.Uint16(b[p:]),
			encodingID: binary.BigEndian.Uint16(b[p+2:]),
			languageID: binary.BigEndian.Uint16(b[p+4:]),
			nameID:     binary.BigEndian.Uint16(b[p+6:]),
			length:     binary.BigEndian.Uint16(b[p+8:]),
			offset:     binary.BigEndian.Uint16(b[p+10:]),
		}
		if strOff+int(rec.offset)+int(rec.length) > len(b) {
			continue
		}
		recs = append(recs, rec)
	}
	return recs, b[strOff:], nil
}

// decodeNameString 按平台编码解码名称字符串。
func decodeNameString(rec nameRecord, storage []byte) string {
	if int(rec.offset)+int(rec.length) > len(storage) {
		return ""
	}
	raw := storage[rec.offset : rec.offset+rec.length]
	switch rec.platformID {
	case 0, 3:
		if len(raw)%2 != 0 {
			raw = raw[:len(raw)-1]
		}
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			u16[i] = binary.BigEndian.Uint16(raw[i*2:])
		}
		return string(utf16.Decode(u16))
	case 1:
		if dec := charmap.Macintosh.NewDecoder(); dec != nil {
			if s, err := dec.String(string(raw)); err == nil {
				return s
			}
		}
		return string(raw)
	default:
		return string(raw)
	}
}

// nameValue 是一条要写入新 name 表的字符串。
type nameValue struct {
	id  uint16
	str string
}

// buildName 构造 name 表：保留基础字体的版权、许可等信息，替换字体名，
// 并把补充字体的版权/许可附在对应条目后。每个字型保留自己的字型名，
// Windows 会据此把同一字体的 Regular/Bold/Light 归为一族。
func buildName(base, donor familyNames, family string) ([]byte, error) {
	sub := strings.TrimSpace(base.subfamily)
	if sub == "" {
		sub = "Regular"
	}
	family = strings.TrimSpace(family)
	if family == "" {
		family = "Merged Font"
	}
	legacyFamily, legacySub := legacyNames(family, sub)
	copyright := joinNotice(base.copyright, donor.copyright)
	license := joinNotice(base.license, donor.license)
	licenseURL := joinNotice(base.licenseURL, donor.licenseURL)
	version := base.version
	if version == "" {
		version = "Version 1.000"
	}
	ps := outputPostScriptName(base, family)
	vals := []nameValue{
		{0, copyright},
		{1, legacyFamily},
		{2, legacySub},
		{3, fmt.Sprintf("%s %s; %s; FontMerge", family, sub, version)},
		{4, strings.TrimSpace(family + " " + sub)},
		{5, version},
		{6, ps},
		{7, base.trademark},
		{8, base.manufacturer},
		{9, base.designer},
		{10, fmt.Sprintf("由 FontMerge 合并生成：%s + %s", base.family, donor.family)},
		{11, base.vendorURL},
		{12, base.designerURL},
		{13, license},
		{14, licenseURL},
		{16, family},
		{17, sub},
	}

	type encRecord struct {
		id  uint16
		utf []byte
		bmp bool
	}
	var items []encRecord
	for _, v := range vals {
		v.str = strings.TrimSpace(v.str)
		if v.str == "" {
			continue
		}
		u16 := utf16.Encode([]rune(v.str))
		raw := make([]byte, len(u16)*2)
		bmp := true
		for i, c := range u16 {
			binary.BigEndian.PutUint16(raw[i*2:], c)
			if c >= 0xD800 && c <= 0xDFFF { // 来自非 BMP 码位的代理对
				bmp = false
			}
		}
		items = append(items, encRecord{v.id, raw, bmp})
	}

	count := 0
	for _, it := range items {
		if it.bmp {
			count += 2 // 3/1 与 3/10 各一条
		} else {
			count++ // 只有 3/10 能表示
		}
	}
	strOff := 6 + count*12
	out := make([]byte, strOff)
	binary.BigEndian.PutUint16(out[0:], 0)
	binary.BigEndian.PutUint16(out[2:], uint16(count))
	binary.BigEndian.PutUint16(out[4:], uint16(strOff))
	recIdx := 0
	// 先按记录顺序写入记录，字符串区紧随其后。为简单起见，每条记录单独
	// 存一份字符串（name 表允许重复）。
	for _, it := range items {
		plat := []struct {
			platform, encoding uint16
		}{}
		if it.bmp {
			plat = append(plat, struct{ platform, encoding uint16 }{3, 1})
		}
		plat = append(plat, struct{ platform, encoding uint16 }{3, 10})
		for _, p := range plat {
			b := 6 + recIdx*12
			// 记录先占位，字符串稍后从 strOff 起追加。
			recIdx++
			binary.BigEndian.PutUint16(out[b:], p.platform)
			binary.BigEndian.PutUint16(out[b+2:], p.encoding)
			binary.BigEndian.PutUint16(out[b+4:], 0x0409)
			binary.BigEndian.PutUint16(out[b+6:], it.id)
			off := len(out) - strOff
			out = append(out, it.utf...)
			binary.BigEndian.PutUint16(out[b+8:], uint16(len(it.utf)))
			binary.BigEndian.PutUint16(out[b+10:], uint16(off))
		}
	}
	if len(out)-strOff > 0xFFFF {
		return nil, errors.New("name 字符串区超过 64KB")
	}
	return out, nil
}

// legacyNames 按 RIBBI 规则生成 name ID 1/2。常规、粗体与斜体留在同一
// 族名里；Light、Medium 等字重写成「族名 + 字重」的独立族，倾斜改为
// name ID 2（例如 Light Italic → 族名「Family Light」、字型「Italic」），
// 真实字型名保存在 name ID 17 中，这是 Windows 字体族的通行做法。
func legacyNames(family, sub string) (string, string) {
	switch normalizeStyleName(sub) {
	case "regular":
		return family, "Regular"
	case "bold":
		return family, "Bold"
	case "italic", "oblique", "bolditalic", "boldoblique":
		return family, sub
	}
	weight := stripItalic(sub)
	if weight == "" {
		return family, "Regular"
	}
	legacySub := "Regular"
	if strings.Contains(strings.ToLower(sub), "oblique") {
		legacySub = "Oblique"
	} else if strings.Contains(strings.ToLower(sub), "italic") {
		legacySub = "Italic"
	}
	return strings.TrimSpace(family + " " + weight), legacySub
}

// stripItalic 去掉字型名中的 Italic/Oblique 词，保留字重部分。
func stripItalic(sub string) string {
	var parts []string
	for _, f := range strings.Fields(sub) {
		lower := strings.ToLower(f)
		if lower == "italic" || lower == "oblique" {
			continue
		}
		parts = append(parts, f)
	}
	return strings.Join(parts, " ")
}

func joinNotice(a, b string) string {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	switch {
	case a == "":
		return b
	case b == "" || a == b:
		return a
	default:
		return a + "\n" + b
	}
}

// postScriptName 生成合法的 PostScript 名（ASCII、无空格、≤63 字节）。
func postScriptName(family string) string {
	var b strings.Builder
	for _, r := range family {
		switch {
		case r >= '!' && r <= '~' && r != '[' && r != ']' && r != '(' && r != ')' &&
			r != '{' && r != '}' && r != '<' && r != '>' && r != '/' && r != '%':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	s := b.String()
	s = strings.Trim(s, "-")
	if s == "" {
		s = "FontMerge"
	}
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

// postScriptNameFor 组合族名与字型名，并保证字型名不会因 63 字节上限
// 被截掉，否则同族的不同字型会得到相同的 PostScript 名。
func postScriptNameFor(family, sub string) string {
	fam := postScriptName(family)
	style := postScriptName(sub)
	if style == "" {
		return fam
	}
	room := 63 - len(style) - 1
	if room < 1 {
		return style[:63]
	}
	if len(fam) > room {
		fam = strings.TrimRight(fam[:room], "-")
	}
	return fam + "-" + style
}

// outputPostScriptName 返回 buildName 写入 name ID 6 的 PostScript 名。
// CFF 的 Name INDEX 也使用它，保证 OTF 的字体名与 name 表一致。
func outputPostScriptName(base familyNames, family string) string {
	sub := strings.TrimSpace(base.subfamily)
	if sub == "" {
		sub = "Regular"
	}
	family = strings.TrimSpace(family)
	if family == "" {
		family = "Merged Font"
	}
	return postScriptNameFor(family, sub)
}
