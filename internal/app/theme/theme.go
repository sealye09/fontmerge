// Package theme 定义 FontMerge 的设计系统：token.go 存放 Tailwind CSS 的
// 原始 token；本文件把 MyGo 的 ui.Theme 解析为 shadcn/ui 风格的语义颜色
// 角色。视图只使用这些角色，避免在界面代码里写裸颜色。
package theme

import "github.com/egoist/mygo/ui"

// Theme 是 shadcn/ui 风格的语义主题。颜色角色全部来自 MyGo 主题，
// 因此明暗模式无需各写一套值。
type Theme struct {
	Background ui.Color
	Foreground ui.Color

	Card           ui.Color
	CardForeground ui.Color

	Popover           ui.Color
	PopoverForeground ui.Color

	Primary           ui.Color
	PrimaryForeground ui.Color

	Secondary           ui.Color
	SecondaryForeground ui.Color

	Muted           ui.Color
	MutedForeground ui.Color

	Accent           ui.Color
	AccentForeground ui.Color

	Destructive           ui.Color
	DestructiveForeground ui.Color

	Border ui.Color
	Input  ui.Color
	Ring   ui.Color

	Radius float32
}

// Native 返回应用的界面主题：沿用系统背景、表面与文字色，但把强调色
// 收敛为黑/白墨色，让主操作、选中态与焦点环保持同一种克制的中性强调。
func Native(t *ui.Theme) *ui.Theme {
	n := *t
	if t.Dark {
		n.Accent = ui.RGB(244, 244, 245)
		n.AccentHover = ui.RGB(226, 226, 228)
		n.AccentPressed = ui.RGB(255, 255, 255)
		n.AccentText = ui.RGB(20, 20, 22)
		n.Focus = n.Accent
	} else {
		n.Accent = ui.RGB(23, 23, 26)
		n.AccentHover = ui.RGB(48, 48, 52)
		n.AccentPressed = ui.RGB(8, 8, 10)
		n.AccentText = ui.RGB(250, 250, 250)
		n.Focus = n.Accent
	}
	n.Radius = RadiusMD
	return &n
}

// From 把 MyGo 主题解析为语义主题。accent 用强调色低透明度混到窗口
// 背景上，作为选中态与 hover 的底色。
func From(t *ui.Theme) Theme {
	return Theme{
		Background: t.Background,
		Foreground: t.Text,

		Card:              t.Background,
		CardForeground:    t.Text,
		Popover:           t.Background,
		PopoverForeground: t.Text,

		Primary:           t.Accent,
		PrimaryForeground: t.AccentText,

		Secondary:           t.Surface,
		SecondaryForeground: t.Text,

		Muted:           t.Surface,
		MutedForeground: t.TextMuted,

		Accent:           t.Accent.Alpha(Opacity10).Over(t.Background),
		AccentForeground: t.Text,

		Destructive:           t.Danger,
		DestructiveForeground: t.AccentText,

		Border: t.Border,
		Input:  t.Border,
		Ring:   t.Focus,

		Radius: t.Radius,
	}
}
