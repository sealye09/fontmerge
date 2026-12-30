package app

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"fontmerge/internal/app/theme"
	appui "fontmerge/internal/app/ui"
	"fontmerge/internal/fontmerge"

	"github.com/egoist/mygo/ui"
)

// view 构建窗口的每一帧：标题、可滚动的内容区与固定在底部的操作栏。
// 滚动容器铺满窗口宽度，滚动条因此贴着窗口右缘；内容通过内边距让开它。
func (a *App) view(c *ui.Context) {
	c.SetTheme(theme.Native(c.Theme()))
	th := theme.From(c.Theme())
	root := ui.Column(c).Fill()
	if files := root.DroppedFiles(); len(files) > 0 {
		a.handleDrops(files)
	}
	root.Children(func() {
		a.header(c, th)
		ui.Scroll(c).FillWidth().Grow(1).Clip().Children(func() {
			ui.Column(c).FillWidth().PaddingX(theme.Space8).Children(func() {
				a.fontsSection(c, th)
				ready := a.base.usable() && a.donor.usable()
				if ready {
					a.matchSection(c, th)
				}
				if len(a.outputs) > 0 {
					a.resultSection(c, th)
				}
				if ready && len(a.pairs) > 0 {
					a.scopeSection(c, th)
					a.outputSection(c, th)
				}
				ui.Box(c).Height(theme.Space6)
			})
		})
		a.actions(c, th)
	})
	for _, t := range a.takeToasts() {
		c.AddToast(ui.Toast{Title: t.text, Type: string(t.kind)})
	}
}

// header 是应用图标与字标，不附加说明性文案。
func (a *App) header(c *ui.Context, th theme.Theme) {
	ui.Column(c).FillWidth().PaddingX(theme.Space8).PaddingTop(theme.Space4).Children(func() {
		ui.Row(c).FillWidth().Height(theme.Space12).Gap(theme.Space2p5).
			AlignItems(ui.Center).Children(func() {
			if bmp := iconBitmap(); bmp != nil {
				logo := ui.Box(c).Width(theme.Space8).Height(theme.Space8).
					Radius(theme.RadiusLG).Clip()
				if c.Theme().Dark {
					logo = logo.Border(theme.SpacePx, th.Border)
				}
				logo.Draw(func(p *ui.Painter, r ui.Rect) {
					p.Image(bmp, r, ui.Contain)
				})
			}
			ui.Text(c, "FontMerge").FontSize(theme.FontXL).
				FontWeight(theme.WeightSemiBold).LetterSpacing(-0.2)
		})
		appui.HLine(c, th)
	})
}

// fontsSection 是字体1与字体2的并列入口。
func (a *App) fontsSection(c *ui.Context, th theme.Theme) {
	ui.Column(c).FillWidth().PaddingY(theme.Space5).Gap(theme.Space4).Children(func() {
		a.fontColumns(c, th)
	})
	appui.HLine(c, th)
}

func (a *App) fontColumns(c *ui.Context, th theme.Theme) {
	base := func() { a.fontSlotView(c, th, &a.base, "字体1", false) }
	donor := func() { a.fontSlotView(c, th, &a.donor, "字体2", true) }
	if w, _ := c.Size(); w < theme.ScreenMD {
		ui.Column(c).FillWidth().Gap(theme.Space5).Children(func() {
			base()
			appui.HLine(c, th)
			donor()
		})
		return
	}
	ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Grow(1).BasisPercent(48).Children(base)
		ui.Box(c).Width(theme.SpacePx).FillHeight().Background(th.Border)
		ui.Column(c).Grow(1).BasisPercent(48).Children(donor)
	})
}

// fontSlotView 渲染一个字体槽位：空态是选择入口，加载后展示整组字型。
func (a *App) fontSlotView(c *ui.Context, th theme.Theme, slot *fontSlot, title string, donor bool) {
	ui.Column(c).FillWidth().Gap(theme.Space2p5).MinHeight(theme.Space28).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(theme.FontXS).
				FontWeight(theme.WeightSemiBold).TextColor(th.MutedForeground).Grow(1)
			if len(slot.faces) > 0 {
				if appui.TextButton(c, th, "更换").Disabled(a.running).Clicked() {
					a.pickFonts(slot)
				}
				if appui.TextButton(c, th, "清除").Disabled(a.running).Clicked() {
					if donor {
						a.ClearDonor()
					} else {
						a.ClearBase()
					}
				}
			}
		})
		switch {
		case slot.loading:
			ui.Row(c).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				appui.Muted(c, th, theme.FontSM, "正在读取字体…")
			})
		case len(slot.faces) > 0:
			a.fontInfo(c, th, slot)
		case slot.err != "":
			ui.Text(c, slot.err).FontSize(theme.FontXS).
				TextColor(th.Destructive).Wrap()
			if appui.TextButton(c, th, "重新选择").Clicked() {
				a.pickFonts(slot)
			}
		default:
			a.emptySlot(c, th, slot)
		}
	})
}

// emptySlot 是一个可从文件对话框或拖放填充的选择按钮。
func (a *App) emptySlot(c *ui.Context, th theme.Theme, slot *fontSlot) {
	box := ui.Button(c, "").FillWidth().Height(theme.Space20).
		Gap(theme.Space2).Radius(theme.RadiusLG).
		Label("选择字体文件").Disabled(a.running).
		Tooltip("TTF / TTC / OTF / OTC，可多选，可拖入文件")
	box.Children(func() {
		ui.Icon(c, appui.Plus()).Size(theme.Space5, theme.Space5).
			TextColor(th.MutedForeground)
		ui.Text(c, "选择字体文件").FontSize(theme.FontSM).TextColor(th.MutedForeground)
	})
	if box.Clicked() {
		a.pickFonts(slot)
	}
}

// fontInfo 展示整组字体的族名、字型数量与字型列表。
func (a *App) fontInfo(c *ui.Context, th theme.Theme, slot *fontSlot) {
	ui.Column(c).FillWidth().Gap(theme.Space1).Children(func() {
		ui.Text(c, slot.family()).FontSize(theme.FontLG).
			FontWeight(theme.WeightSemiBold).Ellipsis("…")
		details := fmt.Sprintf("%d 个字型", len(slot.faces))
		if len(slot.paths) > 1 {
			details += fmt.Sprintf(" · %d 个文件", len(slot.paths))
		}
		if n := len(slot.faces) - len(slot.mergableFonts()); n > 0 {
			details += fmt.Sprintf(" · %d 个不可用", n)
		}
		appui.Muted(c, th, theme.FontXS, details)
		ui.Text(c, strings.Join(slot.styleNames(), " · ")).
			FontSize(theme.FontXS).TextColor(th.MutedForeground).Wrap()
		for _, e := range slot.faces {
			if e.info.Problem != "" {
				ui.Text(c, e.label+"："+e.info.Problem).FontSize(theme.FontXS).
					TextColor(th.Destructive).Wrap()
			}
		}
		if slot.err != "" {
			ui.Text(c, slot.err).FontSize(theme.FontXS).
				TextColor(th.Destructive).Wrap()
		}
	})
}

// matchSection 展示自动配对结果；字体1的每个字型都可以手动改选字体2字型。
func (a *App) matchSection(c *ui.Context, th theme.Theme) {
	if len(a.pairs) == 0 && a.analysisErr == "" {
		return
	}
	ui.Column(c).FillWidth().PaddingY(theme.Space5).Gap(theme.Space3).Children(func() {
		appui.SectionTitle(c, th, "字型匹配", func() {
			if len(a.pairs) > 0 {
				appui.Muted(c, th, theme.FontXS, fmt.Sprintf("%d 个字型", len(a.pairs)))
			}
			if a.hasOverrides() {
				ui.Box(c).Width(theme.Space2)
				if appui.TextButton(c, th, "自动").Disabled(a.running).Clicked() {
					a.ResetMatches()
				}
			}
		})
		if a.analysisErr != "" {
			ui.Text(c, a.analysisErr).FontSize(theme.FontXS).TextColor(th.Destructive)
		} else {
			a.matchListView(c, th)
		}
	})
	appui.HLine(c, th)
}

// matchListView 字体1的每个字型一行，右侧下拉框可改选字体2字型。
func (a *App) matchListView(c *ui.Context, th theme.Theme) {
	pairs := a.pairs
	labels := make([]string, 0, len(a.donor.faces))
	for _, d := range a.donor.mergableFonts() {
		labels = append(labels, a.donorLabel(d))
	}
	rows := func(from, to int) func() {
		return func() {
			ui.Column(c).FillWidth().Gap(theme.Space1p5).Children(func() {
				for i := from; i < to && i < len(pairs); i++ {
					a.matchRow(c, th, pairs[i], labels)
				}
			})
		}
	}
	if len(pairs) <= 1 {
		rows(0, len(pairs))()
		return
	}
	half := (len(pairs) + 1) / 2
	appui.TwoColumns(c, theme.Space8, rows(0, half), rows(half, len(pairs)))
}

func (a *App) matchRow(c *ui.Context, th theme.Theme, m fontmerge.Match, donors []string) {
	ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.baseLabel(m.Base)).FontSize(theme.FontXS).
			FontWeight(theme.WeightMedium).TextColor(th.MutedForeground).
			Width(theme.Space28).NoWrap().Ellipsis("…")
		ui.Text(c, "→").FontSize(theme.FontXS).TextColor(th.MutedForeground)
		label := a.donorLabel(m.Donor)
		sel := ui.Select(c, &label, donors).Grow(1).Height(theme.Space9).
			Label(a.baseLabel(m.Base) + " 的字体2 字型").Disabled(a.running)
		if sel.Changed() {
			if d := a.donorByLabel(label); d != nil {
				a.SetMatchDonor(m.Base, d)
			}
		}
	})
}

// scopeSection 展示字符模块与每个模块的合并方式。
func (a *App) scopeSection(c *ui.Context, th theme.Theme) {
	width, _ := c.Size()
	ui.Column(c).FillWidth().PaddingY(theme.Space5).Gap(theme.Space4).Children(func() {
		appui.SectionTitle(c, th, "字符模块", func() {
			if a.analysis == nil {
				return
			}
			base, donor := a.categoryTotals()
			ui.Textf(c, "字体1 %s · 字体2 %s", appui.Comma(base), appui.Comma(donor)).
				FontSize(theme.FontXS).FontWeight(theme.WeightMedium)
			if width < theme.ScreenLG {
				return
			}
			ui.Box(c).Width(theme.Space2)
			for _, mode := range []moduleMode{modeFont1Only, modeFont1First, modeFont2First, modeFont2Only} {
				mode := mode
				if appui.TextButton(c, th, moduleModeLabels[mode]).Disabled(a.running).Clicked() {
					a.SetAllModuleModes(mode)
				}
			}
		})
		switch {
		case a.analyzing:
			ui.Row(c).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c)
				appui.Muted(c, th, theme.FontSM, "正在统计字符…")
			})
		case a.analysisErr != "":
			ui.Text(c, a.analysisErr).FontSize(theme.FontXS).TextColor(th.Destructive)
		case a.analysis != nil:
			a.scopeGrid(c, th)
			for _, w := range a.analysis.Warnings {
				appui.Muted(c, th, theme.FontXS, w)
			}
		}
	})
	appui.HLine(c, th)
}

func (a *App) scopeGrid(c *ui.Context, th theme.Theme) {
	n := len(fontmerge.CategoryList)
	half := (n + 1) / 2
	cells := func(from, to int) func() {
		return func() {
			ui.Column(c).FillWidth().Gap(theme.Space3).Children(func() {
				a.moduleCountHeader(c, th)
				for i := from; i < to && i < n; i++ {
					a.categoryCell(c, th, i)
				}
			})
		}
	}
	appui.TwoColumns(c, theme.Space8, cells(0, half), cells(half, n))
}

// moduleCountHeader 给两列字符数加上字体名表头，列宽与 categoryCell 对齐。
func (a *App) moduleCountHeader(c *ui.Context, th theme.Theme) {
	ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1)
		ui.Text(c, "字体1").FontSize(theme.FontXS).
			TextColor(th.MutedForeground).Width(theme.Space14)
		ui.Text(c, "字体2").FontSize(theme.FontXS).
			TextColor(th.MutedForeground).Width(theme.Space14)
		ui.Box(c).Width(theme.Space28)
	})
}

func (a *App) categoryCell(c *ui.Context, th theme.Theme, i int) {
	cat := fontmerge.CategoryList[i]
	stat := fontmerge.CategoryStat{Info: cat}
	if a.analysis != nil && i < len(a.analysis.Categories) {
		stat = a.analysis.Categories[i]
	}
	ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		ui.Text(c, cat.Name).FontSize(theme.FontSM).Grow(1).
			NoWrap().Ellipsis("…")
		ui.Text(c, appui.Comma(stat.Base)).FontSize(theme.FontXS).
			TextColor(th.MutedForeground).Width(theme.Space14)
		ui.Text(c, appui.Comma(stat.Donor)).FontSize(theme.FontXS).
			TextColor(th.MutedForeground).Width(theme.Space14)
		label := moduleModeLabels[int(a.modules[i])]
		sel := ui.Select(c, &label, moduleModeLabels).
			Width(theme.Space28).Height(theme.Space9).
			Disabled(a.running || stat.Donor == 0).
			Label(cat.Name + " 的合并方式")
		if sel.Changed() {
			if mode, ok := parseModuleMode(label); ok {
				a.SetModuleMode(i, mode)
			}
		}
	})
}

// parseModuleMode 把下拉框标签换回合并方式。
func parseModuleMode(label string) (moduleMode, bool) {
	for i, l := range moduleModeLabels {
		if l == label {
			return moduleMode(i), true
		}
	}
	return modeFont1First, false
}

// resultSection 是合并结果：统计、预览字型切换、样板文字与字形检查。
func (a *App) resultSection(c *ui.Context, th theme.Theme) {
	a.maybePreview(c)
	out := a.selectedOutput()
	if out == nil {
		return
	}
	ui.Column(c).FillWidth().PaddingY(theme.Space5).Gap(theme.Space3).Children(func() {
		appui.SectionTitle(c, th, "合并结果", func() {
			appui.Muted(c, th, theme.FontXS,
				fmt.Sprintf("%d 个文件 · %s", len(a.outputs), appui.HumanSize(totalOutputSize(a.outputs))))
			ui.Box(c).Width(theme.Space2)
			if appui.TextButton(c, th, "打开输出位置").Clicked() {
				a.RevealOutput()
			}
		})
		if len(a.outputs) > 1 {
			ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				appui.FieldLabel(c, th, "预览字型")
				if ui.Select(c, &a.previewStyle, a.resultLabels()).
					Grow(1).Disabled(a.running).Changed() {
					a.OnPreviewStyleChanged()
				}
			})
		}
		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			in := ui.TextInput(c, &a.preview.text).Placeholder("输入预览文字").Grow(1)
			if in.Changed() {
				a.OnSampleChanged()
			}
			if a.preview.busy || a.preview.dirty {
				ui.Spinner(c)
			}
		})
		a.previewPanels(c, th)
		appui.HLine(c, th)
		if a.typeSpecimenPanel(c, th) {
			appui.HLine(c, th)
		}
		a.specimenPanel(c, th)
		if len(out.result.Warnings) > 0 {
			ui.Column(c).FillWidth().Gap(theme.Space0p5).Children(func() {
				for _, w := range out.result.Warnings {
					appui.Muted(c, th, theme.FontXS, w)
				}
			})
		}
		if len(a.mergeErrs) > 0 {
			ui.Column(c).FillWidth().Gap(theme.Space0p5).Children(func() {
				for _, e := range a.mergeErrs {
					ui.Text(c, e).FontSize(theme.FontXS).TextColor(th.Destructive).Wrap()
				}
			})
		}
	})
	appui.HLine(c, th)
}

// previewPanels 并排显示合并前、合并后的同一段样例文字。
func (a *App) previewPanels(c *ui.Context, th theme.Theme) {
	first := func() {
		a.previewPanel(c, th, "合并前", a.preview.baseBmp, a.preview.baseErr)
	}
	second := func() {
		a.previewPanel(c, th, "合并后", a.preview.mergedBmp, a.preview.mergedErr)
	}
	if w, _ := c.Size(); w < theme.ScreenMD {
		ui.Column(c).FillWidth().Gap(theme.Space3).Children(func() { first(); second() })
		return
	}
	ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).BasisPercent(48).Children(first)
		ui.Column(c).Grow(1).BasisPercent(48).Children(second)
	})
}

func (a *App) previewPanel(c *ui.Context, th theme.Theme, title string, bmp *ui.Bitmap, errText string) {
	ui.Column(c).FillWidth().Gap(theme.Space1p5).Children(func() {
		appui.Muted(c, th, theme.FontXS, title)
		box := ui.Box(c).FillWidth().Height(theme.Space28).
			Radius(theme.RadiusMD).Background(theme.White).
			Border(theme.SpacePx, th.Border).Clip()
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			if bmp != nil {
				p.Image(bmp, r, ui.Contain)
			}
		})
		if errText != "" {
			ui.Text(c, errText).FontSize(theme.FontXS).TextColor(th.Destructive)
		} else if bmp == nil {
			appui.Muted(c, th, theme.FontXS, "正在生成预览…")
		}
	})
}

// typeSpecimenPanel 展示合并后字体的样例：字母、符号、连字与中英混排。
func (a *App) typeSpecimenPanel(c *ui.Context, th theme.Theme) bool {
	if a.preview.typeBmp == nil && a.preview.typeErr == "" {
		return false
	}
	ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "字体样例").FontSize(theme.FontSM).Bold().Grow(1)
			if a.preview.typeMissing > 0 {
				ui.Textf(c, "缺失 %d", a.preview.typeMissing).
					FontSize(theme.FontXS).TextColor(th.Destructive)
			}
		})
		box := ui.Box(c).FillWidth().Height(theme.Space80).
			Radius(theme.RadiusMD).Background(theme.White).
			Border(theme.SpacePx, th.Border).Clip().
			Label("字体样例：字母、符号、连字与中文")
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			if a.preview.typeBmp != nil {
				p.Image(a.preview.typeBmp, r, ui.Contain)
			}
		})
		if a.preview.typeErr != "" {
			ui.Text(c, a.preview.typeErr).
				FontSize(theme.FontXS).TextColor(th.Destructive)
		}
	})
	return true
}

// specimenPanel 是合并后的代码与易错字符检查区，缺失字形在图中标红。
func (a *App) specimenPanel(c *ui.Context, th theme.Theme) {
	if a.preview.specimenBmp == nil && a.preview.specimenErr == "" {
		return
	}
	ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "字形检查").FontSize(theme.FontSM).Bold().Grow(1)
			if a.preview.missing > 0 {
				ui.Textf(c, "缺失 %d", a.preview.missing).
					FontSize(theme.FontXS).TextColor(th.Destructive)
			}
		})
		box := ui.Box(c).FillWidth().Height(theme.Space80).
			Radius(theme.RadiusMD).Background(theme.White).
			Border(theme.SpacePx, th.Border).Clip().
			Label("字形检查：示例代码与易错字符")
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			if a.preview.specimenBmp != nil {
				p.Image(a.preview.specimenBmp, r, ui.Contain)
			}
		})
		if a.preview.specimenErr != "" {
			ui.Text(c, a.preview.specimenErr).
				FontSize(theme.FontXS).TextColor(th.Destructive)
		}
	})
}

// outputSection 是字体名称、输出文件夹与输出内容设置。
func (a *App) outputSection(c *ui.Context, th theme.Theme) {
	ui.Column(c).FillWidth().PaddingY(theme.Space5).Gap(theme.Space3).Children(func() {
		ui.Text(c, "输出").FontSize(theme.FontSM).Bold()
		appui.TwoColumns(c, theme.Space8, func() {
			ui.Column(c).FillWidth().Gap(theme.Space1p5).Children(func() {
				appui.FieldLabel(c, th, "字体名称")
				placeholder := a.familySuggestion()
				if placeholder == "" {
					placeholder = "字体名称"
				}
				in := ui.TextInput(c, &a.family).
					Placeholder(placeholder).Disabled(a.running)
				if in.Changed() {
					a.SetFamily(a.family)
				}
			})
		}, func() {
			ui.Column(c).FillWidth().Gap(theme.Space1p5).Children(func() {
				appui.FieldLabel(c, th, "输出文件夹")
				ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c, &a.outputDir).
						Placeholder(a.suggestedDir()).Grow(1).Disabled(a.running)
					if appui.TextButton(c, th, "选择…").Disabled(a.running).Clicked() {
						a.PickOutputDir()
					}
				})
			})
		})
		ui.Row(c).FillWidth().Gap(theme.Space5).AlignItems(ui.Center).Children(func() {
			appui.FieldLabel(c, th, "输出内容")
			for _, v := range outputVariants {
				on := a.outVars[v.key]
				cb := ui.Checkbox(c, &on, v.label).
					Disabled(a.running || !a.variantAvailable(v.key))
				if cb.Changed() {
					a.ToggleOutputVariant(v.key, on)
				}
			}
		})
	})
}

// actions 是底部操作栏：进度、状态与开始按钮。
func (a *App) actions(c *ui.Context, th theme.Theme) {
	ui.Column(c).FillWidth().PaddingX(theme.Space8).PaddingBottom(theme.Space4).Children(func() {
		appui.HLine(c, th)
		ui.Column(c).FillWidth().PaddingTop(theme.Space3).Gap(theme.Space2).Children(func() {
			if a.running {
				ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					ui.Progress(c, a.Progress()).Grow(1)
					ui.Textf(c, "%d%%", int(math.Round(a.Progress()*100))).
						FontSize(theme.FontXS).TextColor(th.MutedForeground)
				})
			}
			ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
				status := a.StatusText()
				if status == "" {
					ui.Box(c).Grow(1)
				} else {
					col := th.MutedForeground
					if a.failed {
						col = th.Destructive
					}
					ui.Text(c, status).FontSize(theme.FontSM).TextColor(col).Grow(1).Ellipsis("…")
				}
				if a.running {
					ui.Spinner(c)
				}
				files := len(a.pairs) * len(a.mergeVariants())
				disabled := a.running || a.analyzing || !a.base.usable() || !a.donor.usable() ||
					len(a.pairs) == 0 || files == 0
				label := "开始合并"
				if files > 1 {
					label = fmt.Sprintf("合并 %d 个文件", files)
				}
				if a.running {
					label = "正在合并"
				} else if len(a.outputs) > 0 {
					label = "重新合并"
				}
				if ui.PrimaryButton(c, label).Disabled(disabled).Clicked() {
					a.StartMerge()
				}
			})
		})
	})
}

// handleDrops 把拖入窗口的字体分配到空槽位；两个槽位都空且恰好两个
// 文件时仍按「基础、补充」依次填入。
func (a *App) handleDrops(paths []string) {
	if a.running {
		return
	}
	var fonts []string
	for _, p := range paths {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".ttf", ".ttc", ".otf", ".otc":
			fonts = append(fonts, p)
		}
	}
	if len(fonts) == 0 {
		a.notify(toastError, "拖入的文件不是支持的字体格式")
		return
	}
	baseEmpty := len(a.base.faces) == 0 && !a.base.loading
	donorEmpty := len(a.donor.faces) == 0 && !a.donor.loading
	switch {
	case len(fonts) == 2 && baseEmpty && donorEmpty:
		a.loadFonts(&a.base, fonts[:1])
		a.loadFonts(&a.donor, fonts[1:])
	case len(fonts) > 2 && baseEmpty && donorEmpty:
		a.groupDrops(fonts)
	case baseEmpty:
		a.loadFonts(&a.base, fonts)
	case donorEmpty:
		a.loadFonts(&a.donor, fonts)
	default:
		a.loadFonts(&a.donor, fonts)
		a.notify(toastInfo, "已替换字体2")
	}
}

// groupDrops 在拖入多个文件时按字体族分组：第一个族填入基础字体，
// 其余族填入补充字体，避免整组文件挤进一个槽位。
func (a *App) groupDrops(paths []string) {
	go func() {
		groups := make(map[string][]string)
		var order []string
		for _, p := range paths {
			faces, err := fontmerge.Load(p)
			if err != nil || len(faces) == 0 {
				continue
			}
			family := faces[0].Inspect().Family
			if _, ok := groups[family]; !ok {
				order = append(order, family)
			}
			groups[family] = append(groups[family], p)
		}
		a.dispatch(func() {
			if a.running || len(a.base.faces) > 0 || len(a.donor.faces) > 0 {
				return
			}
			if len(order) < 2 {
				a.loadFonts(&a.base, paths)
				return
			}
			a.loadFonts(&a.base, groups[order[0]])
			var donors []string
			for _, family := range order[1:] {
				donors = append(donors, groups[family]...)
			}
			a.loadFonts(&a.donor, donors)
		})
	}()
}

func totalOutputSize(outputs []mergeOutput) int64 {
	var n int64
	for _, o := range outputs {
		n += o.size
	}
	return n
}
