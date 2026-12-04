package app

import (
	"bytes"
	_ "embed"
	"image/png"
	"sync"

	"github.com/egoist/mygo/ui"
)

// iconPNG 是应用图标，同时用于窗口、任务栏与页头字标。
//
//go:embed assets/icon.png
var iconPNG []byte

// IconPNG 返回应用图标 PNG 数据，供主程序设置窗口图标。
func IconPNG() []byte { return iconPNG }

// iconBitmap 解码一次图标，供页头绘制。
var iconBitmap = sync.OnceValue(func() *ui.Bitmap {
	img, err := png.Decode(bytes.NewReader(iconPNG))
	if err != nil {
		return nil
	}
	return ui.NewBitmap(img)
})
