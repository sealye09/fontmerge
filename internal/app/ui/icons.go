package appui

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// icons 只解析一次，按需返回界面用的线性图标。
var icons = sync.OnceValue(func() struct{ Plus *ui.SVG } {
	return struct{ Plus *ui.SVG }{
		Plus: ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><path d="M12 5v14M5 12h14"/></svg>`)),
	}
})

// Plus 是添加/选择的细线加号。
func Plus() *ui.SVG { return icons().Plus }
