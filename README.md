# FontMerge

用 MyGo 构建的 Windows 桌面程序：把一款字体的字形补进另一款只含西文的字体，
生成一个可直接安装的合并字体。典型用法是给 JetBrains Mono 这类编程字体补上
微软雅黑的中文、日文假名与希腊/西里尔字母，同时保留原字体的西文外观。

所有解析、合并与预览都在本地完成，字体文件不会上传。

## 功能

- 选择字体1与字体2，支持 TTF/TTC/OTF/OTC 与多选：一次选中同一字体的全部
  字型文件，程序按 `OS/2` 字重、字宽与倾斜自动配对，无需逐个匹配。
  样式推断同时读取 `OS/2`、`head`、`post.italicAngle` 与名称表；`OS/2`
  留成默认值时回退到完整名称、族名、PostScript 名与文件名中的样式词，字型
  名只写了字重时会补上 Italic。
- 字体1的每个字型都可以在「字型匹配」里手动改选字体2字型；「自动」恢复默认匹配。
- 按「字符模块」统计两个字体的内容：西文、CJK 汉字、日文假名、韩文、
  希腊/西里尔、全角字符、半角字符、私有区图标、其它字符。ASCII 与通用
  标点归入半角字符，CJK 标点、全角字母数字与全角形式归入全角字符。
- 每个模块单独选择合并方式：`仅字体1`、`字体1优先`（缺字用字体2）、
  `字体2优先`（缺字用字体1）或`仅字体2`。默认全部为「字体1优先」。
- 加载字体后自动选择：某个模块只有一方有字符时，自动切换到那一方；
  两边都有字符时保持默认的「字体1优先」。
- 自动按 `unitsPerEm` 比例缩放字体2的字形，处理复合字形并分解为简单轮廓。
- 合并前 / 合并后样例预览，可编辑样例文字；多字型结果可切换预览字型。
- 字体样例：用合并后的字体渲染字母、符号、代码连字与中英混排，缺失字形
  标红并计数。
- 字形检查：用一段示例代码与易错字符（引号、破折号、全角标点、数学符号、
  制表符、易混拉丁/希腊/西里尔字母）实测合并结果；缺失字形标红并计数。
- 全部在后台线程执行，界面显示进度，不会卡住窗口。
- 一次合并全部字型，按 `字体名 组合名-字型名.ttf` 写入输出文件夹；每个字型保留
  自己的名称，系统会把它们归为同一字体族。`name` 表会合并两个原字体的
  版权与许可信息。
- 输出内容可选 `CJK`、`NF`（Nerd Font 图标）与 `CJK NF`：拆分同时作用于
  字体1与字体2——`CJK` 去掉所有私有区图标，`NF` 只保留私有区图标，
  `CJK NF` 保留全部。三种组合各自使用独立字体族名（追加
  `CJK`/`NF`/`CJK NF`），文件名由「字体名 组合名-字型名.ttf」组成，
  可同时生成或只生成其一。
- 字体名称默认以占位提示显示，留空时使用「字体1 + 字体2」的建议名；
  输出文件夹默认跟随字体名称变化。

## 运行

需要 Go 1.27+（项目用 [mise](https://mise.jdx.dev/) 固定版本，并已配置
`GOPROXY=https://goproxy.cn`）。

```sh
mise x -- go run .          # 直接运行
mise x -- go tool mygo dev  # 开发模式（热重载）
mise x -- go tool mygo build # 打包到 build/
```

也可以使用 mise 任务：

```sh
mise run dev
mise run build
mise run check   # golangci-lint + 测试
```

## 提取字符子集

引擎也能从字体中只导出指定分类，生成独立字体，例如一份只含 CJK 的
Maple Mono：

```sh
mise x -- go run ./cmd/fontprobe subset \
  MapleMono-NF-CN-Regular.ttf MapleMono-CJK-Regular.ttf cjk "Maple Mono CJK"
```

输出保留源字体的 UPM、垂直度量与空格字形；分类名与界面的字符模块一致
（`latin`、`cjk`、`kana`、`hangul`、`greek-cyrillic`、`punct`、
`private-use`、`other`），可用逗号组合，或写 `all`。注意 `cjk` 只包含中日韩统一表意
文字（汉字）；要包含日文假名与韩文谚文，需同时写 `kana`、`hangul`。
源字体没有的字形无法导出，例如 Maple Mono NF CN 不含谚文。对同一字体的
全部字型使用相同的族名逐个执行，即可得到一个完整的字体族。

子集只输出 `head`、`hhea`、`maxp`、`hmtx`、`loca`、`glyf`、`cmap`、`name`、
`post`、`OS/2` 十张表，源字体的 `GSUB`/`GPOS` 等特性表（连字、样式集、
字距调整）不会带入，适合需要纯净字形集合的场景。

## 使用步骤

1. **字体1**：选择要保留外观的字体，可一次多选全部字型
   （例如 JetBrains Mono 的 Regular、Bold、Italic…）。
2. **字体2**：选择提供其它地区字形的字体，同样可多选
   （例如微软雅黑 `msyh.ttc` 与 `msyhbd.ttc`）。
3. **字型匹配**：程序按字重、字宽与倾斜自动配对；中文没有斜体时，
   斜体字型会取对应字重。配对不合适的字型可在右侧下拉框手动改选，
   标题栏的「自动」恢复默认匹配。
4. **字符模块**：查看两个字体的字符数后为每个模块选择合并方式；默认
   使用字体1，缺字时用字体2，只有一方有字符的模块会自动切换。
5. **输出**：填写字体名称（留空用建议名）、确认输出文件夹，勾选输出内容
   `CJK` / `NF` / `CJK NF`，点击合并按钮。

字体文件也可以直接拖进窗口：拖入两个文件时依次填入两个槽位；两个槽位
都为空时拖入多个文件，会按字体族分组，第一个族作为字体1，其余作为
字体2。

## 支持范围与限制

| 项目 | 支持情况 |
| --- | --- |
| 输入轮廓 | TrueType `glyf`/`loca` 与 CFF1（TTF/TTC/OTF/OTC）；不支持 CFF2 |
| 可变字体 | 不支持 `fvar`/`gvar`，请先导出静态实例 |
| 输出 | 跟随字体1：CFF 字体输出 `.otf`，其余输出 `.ttf`；每个字型一个文件，`post` 表写为 3.0 |
| 字符映射 | 读取 cmap 0/4/6/12；输出 format 4（BMP）与 format 12 |
| 复合字形 | 递归展开为简单轮廓 |
| 彩色字形 | 只保留单色轮廓；没有轮廓的彩色字会被跳过 |
| 字形上限 | 合并后总字形数不得超过 65535 |
| Hinting | 同格式且同为 TrueType 时字体1保留原 hinting；跨格式转换与字体2字形的 hinting 会丢失 |
| OpenType 布局 | 字体1自带表原样保留；字体2字形的 GSUB/GPOS 特性不会一起合并 |

字体2字形按 `字体1 UPM / 字体2 UPM` 缩放，例如 2048 UPM 的微软雅黑
并入 1000 UPM 的 JetBrains Mono。小字号下字体2字形的描边可能与原字体略有差异。

合并结果的 `name` 表会写入新的字体名，同时保留两个原字体的版权与许可字符串。
分发合并字体前请确认原字体许可证允许衍生与再分发。

## 项目结构

```
main.go                     窗口与图标
internal/app/               界面状态、动作、视图与预览
  app.go                    字体加载、分析、合并、对话框、后台任务
  view.go                   立即模式界面
  preview.go                样例文字、示例代码与易错字符渲染
  icon.go                   页头与窗口图标
  assets/icon.png           应用图标
  theme/ ui/                设计 token 与共享组件
internal/fontmerge/         纯 Go 字体引擎
  sfnt.go                   表目录、TTC、字体面解析
  glyph.go                  简单/复合字形解码、缩放、重编码
  outline.go                轮廓读取器与输出格式（TTF/OTF）
  cff.go                    CFF1 解析与 Type 2 charstring 解释
  cffwrite.go               二次轮廓编码为 Type 2 charstring、CFF 表构建
  cmap.go                   cmap 解析与构建
  name.go                   name 表解析与重建
  inspect.go                元数据、分类与可合并性检查
  style.go                  字型特征、去重与自动配对
  merge.go                  合并流程
  subset.go                 提取指定分类的字符子集
  build.go                  sfnt 表重建、校验和、OS/2
cmd/fontprobe/              开发用诊断 CLI（info/tables/merge/subset/render/grid/dump）
cmd/icongen/                生成应用图标与多尺寸预览
```

## 测试

```sh
mise x -- go test ./...
mise x -- go vet ./...
```

字体引擎测试使用自包含的合成 TTF/OTF，并用 `golang.org/x/image/font/sfnt`
校验产物。界面测试通过 `ui.NewTester` 做无头渲染；设置
`FONTMERGE_SHOTS=1` 可在 `internal/app` 下生成界面截图。
