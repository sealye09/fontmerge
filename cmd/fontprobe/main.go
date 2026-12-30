// fontprobe 是开发期诊断工具：查看字体元数据，并试合并或提取两个字体。
//
//	go run ./cmd/fontprobe info <字体文件>
//	go run ./cmd/fontprobe merge <基础字体> <补充字体> [输出.ttf/.otf]
//	go run ./cmd/fontprobe subset <字体> <输出.ttf/.otf> [分类] [字体族名]
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"os"
	"strconv"
	"strings"

	"fontmerge/internal/fontmerge"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Println("用法: fontprobe info|tables <字体> | merge <基础> <补充> [输出] | subset <字体> <输出> [分类] [族名] | render <字体> <输出.png> [字号] | grid <字体> <输出.png> <字符>")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "dump":
		dumpGlyph(os.Args[2], os.Args[3])
	case "grid":
		grid(os.Args[2], os.Args[3], os.Args[4])
	case "render":
		size := 40.0
		if len(os.Args) > 4 {
			size, _ = strconv.ParseFloat(os.Args[4], 64)
		}
		render(os.Args[2], os.Args[3], size)
	case "info":
		faces, err := fontmerge.Load(os.Args[2])
		if err != nil {
			log.Fatal(err)
		}
		for _, f := range faces {
			info := f.Inspect()
			fmt.Printf("#%d %s %s | %s | glyphs=%d chars=%d upem=%d weight=%d color=%v var=%v problem=%q\n",
				info.FaceIndex, info.Family, info.Subfamily, info.Outline, info.NumGlyphs, info.CharCount,
				info.UnitsPerEm, info.WeightClass, info.HasColor, info.Variable, info.Problem)
		}
	case "tables":
		faces, err := fontmerge.Load(os.Args[2])
		if err != nil {
			log.Fatal(err)
		}
		for _, f := range faces {
			fmt.Printf("#%d %d glyphs: %v\n", f.FaceIndex(), f.Inspect().NumGlyphs, f.Tags())
		}
	case "subset":
		if len(os.Args) < 4 {
			log.Fatal("用法: fontprobe subset <字体> <输出.ttf> [分类，如 cjk] [字体族名]")
		}
		faces, err := fontmerge.Load(os.Args[2])
		if err != nil {
			log.Fatal(err)
		}
		cats := map[fontmerge.Category]bool{}
		if len(os.Args) > 4 && os.Args[4] != "" {
			for _, key := range strings.Split(os.Args[4], ",") {
				key = strings.TrimSpace(key)
				if key == "all" {
					for _, c := range fontmerge.CategoryList {
						cats[c.Key] = true
					}
					continue
				}
				cats[fontmerge.Category(key)] = true
			}
		} else {
			cats[fontmerge.CatCJK] = true
		}
		family := ""
		if len(os.Args) > 5 {
			family = os.Args[5]
		}
		res, err := fontmerge.Subset(fontmerge.SubsetOptions{
			Source: faces[0], Family: family, Categories: cats,
			Progress: func(p fontmerge.Progress) {
				fmt.Printf("\r%.0f%% %s", p.Fraction*100, p.Stage)
			},
		})
		if err != nil {
			log.Fatal("\n", err)
		}
		fmt.Printf("\nadded glyphs=%d chars=%d size=%d warnings=%v\n",
			res.AddedGlyphs, res.AddedChars, len(res.Data), res.Warnings)
		if err := os.WriteFile(os.Args[3], res.Data, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote", os.Args[3])
		if f, err := sfnt.Parse(res.Data); err != nil {
			log.Fatal("x/image 解析失败: ", err)
		} else {
			fmt.Printf("x/image OK: numGlyphs=%d\n", f.NumGlyphs())
			for _, s := range []string{"中", "文", "A", "a", "あ"} {
				idx, err := f.GlyphIndex(nil, []rune(s)[0])
				fmt.Printf("  %q -> gid %d (err=%v)\n", s, idx, err)
			}
		}
	case "merge":
		baseFaces, err := fontmerge.Load(os.Args[2])
		if err != nil {
			log.Fatal(err)
		}
		donorFaces, err := fontmerge.Load(os.Args[3])
		if err != nil {
			log.Fatal(err)
		}
		base, donor := baseFaces[0], donorFaces[0]
		a, err := fontmerge.Analyze(base, donor)
		if err != nil {
			log.Fatal(err)
		}
		sel := fontmerge.DefaultCategories()
		for _, c := range fontmerge.CategoryList {
			sel[c.Key] = true
		}
		fmt.Printf("base=%s donor=%s missing=%d selected=%d\n",
			a.Base.Family, a.Donor.Family, a.Missing, a.Summary(sel))
		res, err := fontmerge.Merge(fontmerge.Options{
			Base: base, Donor: donor, Family: a.Base.Family + " + " + a.Donor.Family,
			Categories: sel,
			Progress: func(p fontmerge.Progress) {
				fmt.Printf("\r%.0f%% %s", p.Fraction*100, p.Stage)
			},
		})
		if err != nil {
			log.Fatal("\n", err)
		}
		fmt.Printf("\nadded glyphs=%d chars=%d size=%d warnings=%v\n",
			res.AddedGlyphs, res.AddedChars, len(res.Data), res.Warnings)
		out := "merged" + res.Format.Extension()
		if len(os.Args) > 4 {
			out = os.Args[4]
		}
		if err := os.WriteFile(out, res.Data, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Println("wrote", out)
		if f, err := sfnt.Parse(res.Data); err != nil {
			log.Fatal("x/image 解析失败: ", err)
		} else {
			fmt.Printf("x/image OK: numGlyphs=%d\n", f.NumGlyphs())
			for _, s := range []string{"A", "中", "文", "あ", "한", "ß"} {
				idx, err := f.GlyphIndex(nil, []rune(s)[0])
				fmt.Printf("  %q -> gid %d (err=%v)\n", s, idx, err)
			}
		}
	default:
		log.Fatal("未知命令")
	}
}

// render 用指定字体绘制多行样例并保存 PNG，用于人工检查合并效果。
func render(path, out string, size float64) {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	f, err := opentype.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 144, Hinting: font.HintingFull})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = face.Close() }()
	lines := []string{
		"JetBrains Mono 中文字体合并",
		"汉字 日本語のテキスト カタカナ",
		"한국어 텍스트 Ελληνικά Кириллица",
		"func main() { fmt.Println(\"你好\") }",
	}
	metrics := face.Metrics()
	lineH := metrics.Height.Ceil() + 8
	width := 900
	img := image.NewRGBA(image.Rect(0, 0, width, lineH*len(lines)+20))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.NewUniform(color.RGBA{20, 20, 20, 255}), Face: face}
	for i, line := range lines {
		d.Dot = fixed.P(10, 20+metrics.Ascent.Ceil()+i*lineH)
		d.DrawString(line)
	}
	file, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := png.Encode(file, img); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", out, img.Bounds())
}

// dumpGlyph 打印字符在字体中的字形编号与轮廓信息，用于调试合并结果。
func dumpGlyph(path, chars string) {
	faces, err := fontmerge.Load(path)
	if err != nil {
		log.Fatal(err)
	}
	f := faces[0]
	info := f.Inspect()
	cm, err := f.Chars()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s upem=%d glyphs=%d\n", info.Family, info.UnitsPerEm, info.NumGlyphs)
	for _, r := range chars {
		gid, ok := cm[r]
		if !ok {
			fmt.Printf("%q: 无映射\n", r)
			continue
		}
		cs, err := f.GlyphContours(int(gid))
		if err != nil {
			fmt.Printf("%q: gid=%d 解析失败 %v\n", r, gid, err)
			continue
		}
		xMin, yMin, xMax, yMax := int32(1<<30), int32(1<<30), int32(-1<<30), int32(-1<<30)
		n := 0
		for _, ct := range cs {
			for _, p := range ct {
				xMin, xMax = min(xMin, p.X), max(xMax, p.X)
				yMin, yMax = min(yMin, p.Y), max(yMax, p.Y)
				n++
			}
		}
		fmt.Printf("%q: gid=%d contours=%d points=%d bbox=(%d,%d)-(%d,%d)\n",
			r, gid, len(cs), n, xMin, yMin, xMax, yMax)
	}
}
func grid(path, out, chars string) {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	f, err := opentype.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 40, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = face.Close() }()
	runes := []rune(chars)
	const cell = 80
	cols := 12
	rows := (len(runes) + cols - 1) / cols
	img := image.NewRGBA(image.Rect(0, 0, cols*cell, rows*cell))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.NewUniform(color.Black), Face: face}
	for i, r := range runes {
		x := (i % cols) * cell
		y := (i / cols) * cell
		d.Dot = fixed.P(x+10, y+60)
		d.DrawString(string(r))
		// 细灰框标出单元格。
		for gx := x; gx < x+cell; gx++ {
			img.Set(gx, y, color.RGBA{200, 200, 200, 255})
			img.Set(gx, y+cell-1, color.RGBA{200, 200, 200, 255})
		}
		for gy := y; gy < y+cell; gy++ {
			img.Set(x, gy, color.RGBA{200, 200, 200, 255})
			img.Set(x+cell-1, gy, color.RGBA{200, 200, 200, 255})
		}
	}
	file, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := png.Encode(file, img); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", out, img.Bounds())
}
