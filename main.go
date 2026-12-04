package main

import (
	"log"

	"fontmerge/internal/app"

	"github.com/egoist/mygo"
)

func main() {
	a := app.New()
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title:     "FontMerge",
			Width:     1120,
			Height:    820,
			MinWidth:  920,
			MinHeight: 640,
			StateKey:  "main",
			Content:   a.View(),
		})
		if err := w.SetIcon(app.IconPNG()); err != nil {
			log.Printf("设置窗口图标失败: %v", err)
		}
		a.SetWindow(w)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
