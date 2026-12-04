// Package appui 提供 FontMerge 的共享界面组件：分节标题、细线、小按钮、
// 双列布局与文本格式化。组件只依赖设计 token，不接触 App 状态。
package appui

import (
	"fmt"
	"strings"

	"fontmerge/internal/app/theme"

	"github.com/egoist/mygo/ui"
)

// SectionTitle 渲染分节标题与右侧操作区。
func SectionTitle(c *ui.Context, th theme.Theme, title string, trailing func()) {
	ui.Row(c).FillWidth().Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(theme.FontSM).Bold().Grow(1)
		if trailing != nil {
			ui.Row(c).Gap(theme.Space2).AlignItems(ui.Center).Children(trailing)
		}
	})
}

// FieldLabel 是表单字段的简短标签。
func FieldLabel(c *ui.Context, th theme.Theme, label string) {
	ui.Text(c, label).FontSize(theme.FontXS).TextColor(th.MutedForeground)
}

// TextButton 是无边框的次级操作，悬停时浮现浅色底。
func TextButton(c *ui.Context, th theme.Theme, label string) ui.Element {
	b := ui.Button(c, label).
		FontSize(theme.FontXS).
		PaddingY(theme.Space1).
		PaddingX(theme.Space2).
		Radius(theme.RadiusMD).
		Border(0, th.Border).
		Background(ui.Transparent).
		TextColor(th.MutedForeground)
	if b.Hovered() {
		b.Background(th.Muted).TextColor(th.Foreground)
	}
	return b
}

// HLine 是贯穿内容区的细分隔线。
func HLine(c *ui.Context, th theme.Theme) {
	ui.Box(c).FillWidth().Height(theme.SpacePx).Background(th.Border)
}

// Muted 是次要说明文字的简写。
func Muted(c *ui.Context, th theme.Theme, size float32, s string) {
	ui.Text(c, s).FontSize(size).TextColor(th.MutedForeground)
}

// TwoColumns 在宽窗口排成两列，窄窗口排成一列；每项均分宽度。
func TwoColumns(c *ui.Context, gap float32, first, second func()) {
	if w, _ := c.Size(); w < theme.ScreenMD {
		ui.Column(c).FillWidth().Gap(gap).Children(func() { first(); second() })
		return
	}
	ui.Row(c).FillWidth().Gap(gap).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Grow(1).BasisPercent(48).Children(first)
		ui.Column(c).Grow(1).BasisPercent(48).Children(second)
	})
}

// Comma 把整数按千位加逗号，便于阅读统计数字。
func Comma(n int) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// HumanSize 把字节数格式化为易读大小。
func HumanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
