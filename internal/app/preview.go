package app

import (
	"errors"
	"image"
	"image/color"
	stddraw "image/draw"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// previewScale 是预览图的超采样倍数，界面缩放显示时更清晰。
const previewScale = 2

var (
	specInk     = color.RGBA{R: 24, G: 24, B: 27, A: 255}
	specLabel   = color.RGBA{R: 113, G: 113, B: 122, A: 255}
	specMissing = color.RGBA{R: 185, G: 28, B: 28, A: 255}
	specCodeBg  = color.RGBA{R: 244, G: 244, B: 245, A: 255}
	specRule    = color.RGBA{R: 228, G: 228, B: 231, A: 255}
)

// specimenCode 用一段真实代码检查标点、缩进与中英混排。
var specimenCode = []string{
	"for ch, gid := range donor.Chars() {",
	"    if !base.Has(ch) {",
	"        base.Add(ch, gid) // 中文 かな 한글",
	"    }",
	"}",
}

// specimenGroups 是编程与中文排版中最容易缺字或混淆的字符。
var specimenGroups = []struct{ label, chars string }{
	{"易混", "0O1lI| rn m cl d éèêëñü"},
	{"引号", "“”‘’«»‹›„‟"},
	{"标点", "-–—―…·・.,:;!?"},
	{"中文", "，。、；：！？「」『』（）【】《》〈〉"},
	{"数学", "≠≤≥≈∞∑√±×÷→←↑↓↔⇒"},
	{"制表", "┌─┬┐├┼┤└┴┘═║╔╗╚╝"},
}

// typeSpecimenLines 是字体样例的固定内容：字母、符号、代码连字与中英混排。
var typeSpecimenLines = []string{
	"abcdefghijklmnopqrstuvwxyz",
	"~!@#$%^&* {} [] () I1l O0o",
	`!== \ <= #{ -> ~@ |> 0x12`,
	"|=>==<==>=|======|===|===>",
	"<---|--|--------|-<->--<-|",
	"[INFO] todo)) fixme))",
	"Input your text here.",
	"中文测试：“‘’” …… —— ，。",
}

// parsePreviewFont 解析字体数据，供一次预览中的多个渲染复用。
func parsePreviewFont(data []byte) (*opentype.Font, error) {
	if len(data) == 0 {
		return nil, errors.New("字体数据为空")
	}
	return opentype.Parse(data)
}

// renderSample 用给定字体数据绘制样例文字，返回白底黑字的位图。
func renderSample(fontData []byte, text string, pointSize float64) (image.Image, error) {
	f, err := parsePreviewFont(fontData)
	if err != nil {
		return nil, err
	}
	return renderSampleWith(f, text, pointSize)
}

// renderSampleWith 用已解析的字体绘制样例文字。
func renderSampleWith(f *opentype.Font, text string, pointSize float64) (image.Image, error) {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size: pointSize, DPI: 72 * previewScale, Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = face.Close() }()

	lines := previewLines(text)
	if len(lines) == 0 {
		return nil, errors.New("样例文字为空")
	}
	const pad = 24
	metrics := face.Metrics()
	lineH := metrics.Height.Ceil() + 6*previewScale
	maxW := 0
	for _, line := range lines {
		if w := font.MeasureString(face, line); w.Ceil() > maxW {
			maxW = w.Ceil()
		}
	}
	width := maxW + 2*pad
	width = min(max(width, 480), 2000)
	height := len(lines)*lineH + 2*pad
	if height <= 0 || width <= 0 {
		return nil, errors.New("预览尺寸异常")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	stddraw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	d := font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(specInk),
		Face: face,
	}
	ascent := metrics.Ascent.Ceil()
	for i, line := range lines {
		d.Dot = fixed.P(pad, pad+ascent+i*lineH)
		d.DrawString(line)
	}
	return img, nil
}

// renderSpecimen 绘制字形检查图：示例代码与易错字符，缺失字形标红。
// 返回缺失字符集合，便于界面提示。
func renderSpecimen(fontData []byte) (image.Image, map[rune]bool, error) {
	f, err := parsePreviewFont(fontData)
	if err != nil {
		return nil, nil, err
	}
	return renderSpecimenWith(f)
}

func renderSpecimenWith(f *opentype.Font) (image.Image, map[rune]bool, error) {
	codeFace, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size: 16, DPI: 72 * previewScale, Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = codeFace.Close() }()
	labelFace, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size: 12, DPI: 72 * previewScale, Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = labelFace.Close() }()

	const (
		width  = 1800
		pad    = 40
		labelW = 92
	)
	metrics := codeFace.Metrics()
	lineH := metrics.Height.Ceil() + 2*previewScale
	inner := 10 * previewScale
	codeH := len(specimenCode)*lineH + 2*inner
	rows := (len(specimenGroups) + 1) / 2
	groupsTop := pad + codeH + 16*previewScale + 2 + 12*previewScale
	height := groupsTop + rows*lineH + pad
	if height <= 0 {
		return nil, nil, errors.New("预览尺寸异常")
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	stddraw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	codeRect := image.Rect(pad, pad, width-pad, pad+codeH)
	stddraw.Draw(img, codeRect, image.NewUniform(specCodeBg), image.Point{}, stddraw.Src)

	missing := make(map[rune]bool, 8)
	d := font.Drawer{Dst: img, Face: codeFace}
	ascent := metrics.Ascent.Ceil()
	y := codeRect.Min.Y + inner + ascent
	for _, line := range specimenCode {
		d.Dot = fixed.P(pad+inner, y)
		drawRunes(&d, f, line, missing)
		y += lineH
	}

	y = codeRect.Max.Y + 16*previewScale
	stddraw.Draw(img, image.Rect(pad, y, width-pad, y+2),
		image.NewUniform(specRule), image.Point{}, stddraw.Src)
	groupsTop = y + 12*previewScale

	labelD := font.Drawer{Dst: img, Src: image.NewUniform(specLabel), Face: labelFace}
	runD := font.Drawer{Dst: img, Face: codeFace}
	for i, g := range specimenGroups {
		col, row := i/rows, i%rows
		x := pad + col*(width/2)
		baseline := groupsTop + row*lineH + ascent
		labelD.Dot = fixed.P(x, baseline)
		labelD.DrawString(g.label)
		runD.Dot = fixed.P(x+labelW, baseline)
		drawRunes(&runD, f, g.chars, missing)
	}
	return img, missing, nil
}

// renderTypeSpecimen 绘制字体样例（字母、符号、连字与中英混排）。
func renderTypeSpecimen(fontData []byte, title string) (image.Image, map[rune]bool, error) {
	f, err := parsePreviewFont(fontData)
	if err != nil {
		return nil, nil, err
	}
	return renderTypeSpecimenWith(f, title)
}

// renderTypeSpecimenWith 用已解析的字体绘制字体样例：大号字体名，加上
// 字母、符号、代码连字与中文测试行；缺失字形标红并返回。
func renderTypeSpecimenWith(f *opentype.Font, title string) (image.Image, map[rune]bool, error) {
	titleFace, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size: 22, DPI: 72 * previewScale, Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = titleFace.Close() }()
	bodyFace, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size: 15, DPI: 72 * previewScale, Hinting: font.HintingNone,
	})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = bodyFace.Close() }()

	const (
		width = 1800
		pad   = 48
	)
	tm := titleFace.Metrics()
	bm := bodyFace.Metrics()
	lineH := bm.Height.Ceil() + 8*previewScale
	titleH := tm.Height.Ceil()
	height := pad*2 + titleH + 10*previewScale + 2 + 14*previewScale +
		len(typeSpecimenLines)*lineH
	if height <= 0 {
		return nil, nil, errors.New("预览尺寸异常")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	stddraw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)

	if strings.TrimSpace(title) == "" {
		title = "FontMerge"
	}
	titleD := font.Drawer{Dst: img, Src: image.NewUniform(specInk), Face: titleFace}
	titleD.Dot = fixed.P(pad, pad+tm.Ascent.Ceil())
	titleD.DrawString(title)

	y := pad + titleH + 10*previewScale
	stddraw.Draw(img, image.Rect(pad, y, width-pad, y+2),
		image.NewUniform(specRule), image.Point{}, stddraw.Src)
	y += 14 * previewScale

	missing := make(map[rune]bool, 4)
	bodyD := font.Drawer{Dst: img, Face: bodyFace}
	for _, line := range typeSpecimenLines {
		bodyD.Dot = fixed.P(pad, y+bm.Ascent.Ceil())
		drawRunes(&bodyD, f, line, missing)
		y += lineH
	}
	return img, missing, nil
}

// drawRunes 逐字符绘制，缺失字形计入 missing 并标红。逐字符绘制便于
// 让缺字在整段文本中直接显形。
func drawRunes(d *font.Drawer, f *opentype.Font, s string, missing map[rune]bool) {
	var buf sfnt.Buffer
	for _, r := range s {
		gid, err := f.GlyphIndex(&buf, r)
		if err == nil && gid == 0 && !unicode.IsSpace(r) {
			missing[r] = true
			d.Src = image.NewUniform(specMissing)
		} else {
			d.Src = image.NewUniform(specInk)
		}
		d.DrawString(string(r))
	}
}


// previewLines 清理样例文字：自动折行，最多 6 行，避免生成过宽的
// 预览图。中日韩字符按两个西文字符宽度计算。
func previewLines(text string) []string {
	raw := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var lines []string
	for _, line := range raw {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, wrapped := range wrapPreview(line, 60) {
			lines = append(lines, wrapped)
			if len(lines) == 6 {
				return lines
			}
		}
	}
	return lines
}

// wrapPreview 按显示宽度折行；优先在空格处断开西文单词，超长单词
// （或连续的中日韩文字）按宽度硬折。
func wrapPreview(line string, maxCells int) []string {
	var out []string
	var cur strings.Builder
	cells := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			cells = 0
		}
	}
	words := strings.Split(line, " ")
	for _, word := range words {
		wc := textCells(word)
		space := 0
		if cur.Len() > 0 {
			space = 1
		}
		if cur.Len() > 0 && cells+space+wc > maxCells {
			flush()
			space = 0
		}
		if wc > maxCells {
			// 超长单词：按字符硬折。
			for _, r := range word {
				rw := 1
				if r > 0x2E80 {
					rw = 2
				}
				if cells+rw > maxCells && cur.Len() > 0 {
					flush()
				}
				cur.WriteRune(r)
				cells += rw
			}
			continue
		}
		if space > 0 {
			cur.WriteByte(' ')
			cells++
		}
		cur.WriteString(word)
		cells += wc
	}
	flush()
	if len(out) == 0 {
		return []string{line}
	}
	return out
}

func textCells(s string) int {
	n := 0
	for _, r := range s {
		if r > 0x2E80 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
