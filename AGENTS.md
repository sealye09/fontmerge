# AGENTS.md

FontMerge 是一个 MyGo 桌面应用 + 纯 Go TrueType 合并引擎。本文件说明开发约定、
关键不变量与验证方式。

## 常用命令

```sh
mise x -- go build ./...
mise x -- go test ./...
mise x -- go vet ./...
mise x -- go tool mygo vet ./...
mise x -- go tool mygo dev      # 开发模式运行
mise x -- go tool mygo build    # 打包到 build/
go run ./cmd/fontprobe --help   # 字体引擎诊断
```

工具链由 `.mise.toml` 固定（Go 1.27.4、golangci-lint 2.15.0）。本机已设置
`GOPROXY=https://goproxy.cn`。不要运行全仓库格式化。

## 架构

- `main.go` 只负责创建窗口、用 `app.IconPNG()` 设置图标、绑定 `app.New()` 并启动 MyGo。
- `internal/app` 是界面层：
  - `App` 状态只在 UI 主线程读写。
  - 后台任务通过 `a.dispatch` 把结果提交回主线程；`a.win == nil` 时直接执行，
    便于测试。
  - 加载、分析、合并、预览都用递增的 generation（`slot.gen`、`analyzeGen`、
    `jobGen`、`preview.gen`）丢弃过期异步结果。新增异步任务时必须沿用该模式。
  - `view.go` 只读状态并触发动作，不直接改状态。
  - 两个字体槽位分别叫「字体1」「字体2」，保存一组文件与字体面：
    `StyleFaces` 按字重/字宽/倾斜去重并排序，`MatchStyles` 为字体1的每个
    字型自动选择最接近的字体2字型。界面不再提供逐个字体面的选择。拖入
    多个文件时按字体族分组填入两个槽位。
  - 「字型匹配」字体1的每个字型一行，右侧下拉框可手动改选字体2字型；改选
    结果保存在 `overrides`，重新加载字体时清空，标题栏的「自动」恢复默认
    配对。样式推断读取 OS/2、head、post.italicAngle 与名称表（字型名、完整
    名称、族名、PostScript 名、文件名）；OS/2 留成默认 400/5 时以名称为准。
    同一字重有多种写法时保留 Regular、SemiBold 等标准名称，字型名缺少
    Italic 但其它来源表明倾斜时补上后缀。
  - 合并以字型为单位批量执行，输出 `字体名 组合名-字型名.ttf` 或 `.otf`
    （跟随字体1的轮廓类型）；单个字型失败不会中断整批，错误列在结果区。
    输出文件夹默认是「文档/字体名」。
  - 「输出」区可选择输出内容 `CJK`、`NF`、`CJK NF`：拆分同时作用于字体1
    与字体2——CJK 写除私有区图标外的全部内容，NF 只写私有区图标，
    CJK NF 写全部。每个组合使用独立字体族名（追加 `CJK`/`NF`/`CJK NF`），
    文件名由「字体名 组合名-字型名.ttf/.otf」组成，所有文件写入输出文件夹根部。
    默认只选内容最全的单一组合，用户手动
    勾选后只剔除不可用组合。字体名称默认以占位提示显示，留空时使用建议
    名；输出文件夹默认随字体名称变化。预览按需从磁盘读取输出文件，不长期
    保留全部字体数据。输入与输出都支持 OTF：CFF 字体作为字体1时默认输出
    OTF，作为字体2时其轮廓会转换为二次曲线后合并。
  - 「字符模块」按分类列出西文、CJK、假名、韩文、希腊/西里尔、
    全角字符、半角字符、私有区图标与其它字符，每个模块单独选择合并方式：`仅字体1`、
    `字体1优先`（缺字用字体2）、`字体2优先`（缺字用字体1）或`仅字体2`。
    默认全部为`字体1优先`；分析完成后，只有一方有字符的模块会自动切到
    那一方。字体1的 cmap 会按输出组合与「仅字体2」模块过滤，被拆走的
    分类只移除映射，字形数据仍保留在文件中。
  - `preview.go` 渲染样例文字、「字体样例」（字母、符号、连字与中英混排）
    以及「示例代码 + 易错字符」的合并后字形检查图；缺失字形标红并计数。
    多字型结果用下拉框切换预览；预览时复用一次解析的字体，避免重复解析
    大字体。
  - `icon.go` 嵌入 `assets/icon.png`，同时供窗口图标与页头字标使用。
  - 字体文件对话框与消息框使用 `mygo.Dialog`，需在 goroutine 中调用。
- `internal/fontmerge` 是纯 Go 字体引擎，不依赖 UI：
  - `sfnt.go`：表目录、TTC、字体面、独立字体导出。
  - `glyph.go`：复合字形递归展开、坐标缩放、简单字形编解码。
  - `outline.go`：按轮廓类型选择读取器，并定义输出格式（TTF/OTF）与扩展名。
  - `cff.go`：CFF1 表解析与 Type 2 charstring 解释；三次曲线转为二次曲线，
    支持 CID 字体的 FDArray/FDSelect。
  - `cffwrite.go`：把二次轮廓编码成 Type 2 charstring，组装 CID-keyed
    CFF1 表（OTF 输出）。
  - `cmap.go`：cmap 0/4/6/12 解析，format 4 + 12 构建。
  - `name.go`：name 表解码、重建与字体名净化；按 RIBBI 规则写 name ID
    1/2/16/17，保证同一字体的多个字型归为一族。
  - `inspect.go`：元数据、可合并性、字符分类与 `Analyze`。基本拉丁与
    拉丁扩展归入 `CatLatin`，私有区归入 `CatNerd`；控制符与变体选择符
    仍排除。
  - `style.go`：字重/字宽/倾斜特征、同样式去重与自动配对；倾斜依次读取
    OS/2、head、post.italicAngle 与名称；OS/2 为默认值时回退到完整名称、
    族名、PostScript 名与文件名。
  - `merge.go`：字形选择、去重、缩放、hmtx/head/hhea/maxp/OS2 重建。
  - `subset.go`：用「.notdef + 空格」构造最小基础字体，复用 `Merge` 只导出
    指定分类的字符，生成独立字体（供只含 CJK 等子集场景使用）。
  - `build.go`：表排序、对齐、校验和与 `head.checkSumAdjustment`。

## 字体引擎不变量

- 支持 TrueType `glyf`/`loca` 与 CFF1 轮廓；CFF2、可变字体与彩色轮廓
  通过 `Info.Problem` 拒绝或降级。输出格式由 `Options.Format` 决定，
  `FormatAuto` 跟随字体1：CFF→OTF，其余→TTF。
- 跨格式输出会按轮廓重新编码：TrueType→CFF 会丢弃 hinting；CFF→TrueType
  会把三次曲线转成二次曲线，同样丢弃 hinting。
- CFF 输出为 CID-keyed、单一 FD、无局部子程序；字形坐标直接使用字体
  单位，`FontMatrix` 按 `1/upem` 写入。
- 默认只追加字体1缺少的码位；`Options.Override` 指定的分类允许字体2
  字形覆盖同名码位。
- 字体2字形统一保持 donor GID 去重；同一 GID 的多个码位指向同一个新字形。
- 新字形在 `baseNum` 之后追加，输出总字形数不得超过 65535。
- 字体2轮廓按 `baseUPM / donorUPM` 缩放；空白非空格字形跳过。
- 输出 cmap 使用 format 4（仅 BMP）与 format 12（全 Unicode）共享 subtable。
- `head.checkSumAdjustment` 必须先清零再计算整个文件校验和。
- 删除与旧字形数量/布局绑定的表：`DSIG`、`hdmx`、`LTSH`、`VDMX`、
  `vhea`/`vmtx`/`VORG`、可变字体表。基础字体其它表原样保留。

### 简单字形编码陷阱

`encodeSimpleGlyph` 的 flag 位必须成对正确：

- 短坐标（`0x02`/`0x04`）的 SAME 位（`0x10`/`0x20`）表示「增量为正」。
- 长坐标没有短坐标标志，此时 SAME 位**必须为 0**，否则解析端会把增量读成 0。
- 增量为 0 时才设置 SAME 位。
- 不允许出现 `|delta| > 32767`。

破坏该规则会产生巨大的黑色三角形。`TestCmapRoundtrip` 与真实字体渲染用于兜底。

## 测试

- `internal/fontmerge/synthetic_test.go` 自带合成 TTF 构造器，覆盖 cmap
  往返、密集 cmap、缩放 + 复合字形合并、TTC 解析，并用
  `golang.org/x/image/font/sfnt` 验证输出可解析。
- `internal/fontmerge/style_test.go` 覆盖字重/字宽/倾斜推断（含文件名回退）、
  配对打分、同样式去重、私有区分类与合并，以及真实字体合并后每个字型
  保留名称。
- `internal/fontmerge/cff_test.go` 自带合成 OTF/CFF 构造器，覆盖 CFF 轮廓
  解析、CFF 作为字体1/字体2、TTF↔OTF 转换与 CFF 子集输出。
- `internal/app/view_test.go` 用 `ui.NewTester` 做无头布局测试；真实字体测试在
  字体不存在时自动跳过。
- `FONTMERGE_SHOTS=1 mise x -- go test ./internal/app -run Visual` 生成
  `.tmp-ui-empty.png`、`.tmp-ui-loaded.png`、`.tmp-ui-narrow.png`、
  `.tmp-ui-dark.png`、`.tmp-ui-result.png` 与 `.tmp-ui-specimen.png`。
- `cmd/fontprobe` 可对真实字体执行 `info`、`tables`、`merge`、`subset`、
  `render`、`grid`、`dump`，是排查真实字体兼容性的首选工具。`subset` 用法：
  `go run ./cmd/fontprobe subset <字体> <输出.ttf/.otf> [cjk|all|分类,分类] [族名]`。

新增合并逻辑时，至少补一个合成字体测试；改编码/坐标逻辑时必须保留往返测试。

## UI 约定

- 使用 MyGo 立即模式 API：`ui.Column`/`ui.Row`/`ui.Text`/`ui.Button` 等，
  每帧重建元素。
- 设计 token 在 `internal/app/theme`，共享组件在 `internal/app/ui`。避免硬编码
  间距、字号与语义色。`theme.Native` 把强调色收敛为黑/白墨色，主按钮、选中态
  与焦点环共用它。
- 界面只保留操作、数据与必要的字段标签：不写标语、解释性副标题、空态提示或
  装饰徽章。空态由入口控件本身说明，未选齐字体时隐藏「字符模块」和「输出」。
- 分节用细分隔线组织，不使用重复卡片；次要操作用 `appui.TextButton`，主操作
  用 `ui.PrimaryButton`。
- 响应式断点使用 `theme.ScreenMD`；字体区域用 `appui.TwoColumns`。
- 文件对话框、合并和预览均为异步，界面必须在 `running`/`analyzing`/`busy`
  时禁用会改变输入的操作。
