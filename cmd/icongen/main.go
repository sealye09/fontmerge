// icongen 生成应用图标 internal/app/assets/icon.png：深色圆角方块上是
// 白色西文 A，右下角蓝色印章承载中文「中」。设置 ICON_PREVIEW=1 会额外
// 输出多尺寸明暗预览 .tmp-icon-preview.png。仅开发时使用。
//
//	go run ./cmd/icongen
package main

import (
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/png"
	"log"
	"os"

	"fontmerge/internal/fontmerge"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const scale = 4

func main() {
	size := 256 * scale
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	fillRoundRect(img, img.Bounds(), 56*scale, color.RGBA{24, 24, 27, 255})

	// 大号西文 A 作为主形，右下角蓝色印章承载中文「中」。
	drawText(img, `C:\Windows\Fonts\JetBrainsMonoNerdFont-Bold.ttf`, "A",
		26*scale, 198*scale, 170*scale, color.RGBA{250, 250, 250, 255})
	fillRoundRect(img, image.Rect(150*scale, 146*scale, 224*scale, 220*scale),
		18*scale, color.RGBA{59, 130, 246, 255})
	donor := `C:\Windows\Fonts\msyhbd.ttc`
	if _, err := os.Stat(donor); err != nil {
		donor = `C:\Windows\Fonts\msyh.ttc`
	}
	drawText(img, donor, "中", 159*scale, 206*scale, 52*scale, color.RGBA{250, 250, 250, 255})

	small := image.NewRGBA(image.Rect(0, 0, 256, 256))
	xdraw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), xdraw.Over, nil)
	if err := os.MkdirAll("internal/app/assets", 0o755); err != nil {
		log.Fatal(err)
	}
	f, err := os.Create("internal/app/assets/icon.png")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, small); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote internal/app/assets/icon.png")
	if os.Getenv("ICON_PREVIEW") != "" {
		writePreview(small)
	}
}

func fillRoundRect(img *image.RGBA, r image.Rectangle, radius int, c color.RGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if insideRoundRect(x, y, r, radius) {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func insideRoundRect(x, y int, r image.Rectangle, radius int) bool {
	cx := min(max(x, r.Min.X+radius), r.Max.X-1-radius)
	cy := min(max(y, r.Min.Y+radius), r.Max.Y-1-radius)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= radius*radius
}

// writePreview 输出多尺寸、明暗两种背景的图标预览，便于检查小尺寸清晰度。
func writePreview(icon image.Image) {
	sizes := []int{16, 24, 32, 48, 64, 96, 128}
	const gap, rowH = 20, 128
	width := gap
	for _, s := range sizes {
		width += s + gap
	}
	height := gap*3 + rowH*2
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	stddraw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	x := gap
	for _, s := range sizes {
		scaled := image.NewRGBA(image.Rect(0, 0, s, s))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), icon, icon.Bounds(), xdraw.Over, nil)
		y := gap + (rowH-s)/2
		stddraw.Draw(dst, image.Rect(x, y, x+s, y+s), scaled, image.Point{}, stddraw.Over)
		y2 := gap*2 + rowH + (rowH-s)/2
		stddraw.Draw(dst, image.Rect(x-6, y2-6, x+s+6, y2+s+6),
			image.NewUniform(color.RGBA{63, 63, 70, 255}), image.Point{}, stddraw.Src)
		stddraw.Draw(dst, image.Rect(x, y2, x+s, y2+s), scaled, image.Point{}, stddraw.Over)
		x += s + gap
	}
	f, err := os.Create(".tmp-icon-preview.png")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, dst); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote .tmp-icon-preview.png")
}

func drawText(dst *image.RGBA, path, text string, x, baseline, size int, c color.Color) {
	faces, err := fontmerge.Load(path)
	if err != nil {
		log.Fatal(err)
	}
	data, err := faces[0].Standalone()
	if err != nil {
		log.Fatal(err)
	}
	f, err := opentype.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = face.Close() }()
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, baseline)}
	d.DrawString(text)
}
