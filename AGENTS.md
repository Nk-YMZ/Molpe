# AGENTS.md — 木末（Molpe）

## 项目定位

仅面向 Linux 现代终端的网易云音乐 TUI 播放器。功能克制、界面美观、运行稳定、资源占用低，不复刻完整的网易云客户端。

核心需求：

- 登录网易云账号
- 查看用户收藏和创建的歌单及其中歌曲
- 播放、暂停、上一首、下一首
- 顺序播放、列表循环和可靠的随机播放
- “下一首播放”队列，用户指定的歌曲拥有最高播放优先级
- 支持 Hi-Res 音质
- 通过 MPRIS 与 Linux 桌面环境通信，接受 KDE 媒体组件和媒体键控制
- 前后端分离：TUI 可转入后台（仅保留播放守护进程，仅接受 MPRIS 控制），重开 TUI 即恢复；
  完全退出后停止播放并清理相关进程

## 技术路线

- Go 开发
- Bubble Tea v2 / Bubbles v2 / Lip Gloss v2 构建 TUI（注意：v2 导入路径为 `charm.land/...`，如 `charm.land/bubbletea/v2`）
- 网易云接口全部走 EAPI（官方客户端通道），以固定的 PC 客户端身份请求；加解密、设备身份、
  会话与传输层由 `internal/netease` 自研（仅标准库，不引入第三方网易云 API 封装），
  传输使用 req/v3 的 Chrome TLS 指纹（见「已知坑」）
- mpv 负责音频播放和解码，通过 IPC（JSON IPC socket）控制
- D-Bus/MPRIS 与桌面环境集成（预计使用 godbus/dbus 类库）
- 统一配置文件，遵循 XDG 目录规范（`$XDG_CONFIG_HOME`、`$XDG_DATA_HOME`、`$XDG_CACHE_HOME`）

## 项目结构

```
main.go              入口：子命令分发（`molpe` TUI 前端 / `molpe daemon` 播放守护进程）+ systemd 拉起
internal/config/     XDG 目录解析；面向用户的 config.json（音质偏好等）
internal/netease/    网易云接口封装（EAPI、PC 客户端身份）：登录会话与设备持久化、二维码登录、账号与续期、歌单、歌词、播放地址
internal/player/     mpv 子进程控制（JSON IPC over unix socket）
internal/queue/      播放队列核心逻辑（纯逻辑、可单测）
internal/mpris/      MPRIS2 D-Bus 服务：向桌面环境暴露元数据/状态，接收媒体控制
internal/server/     播放守护进程：聚合 netease/queue/player/mpris，单事件循环 + IPC 服务
internal/ipc/        前后端通信协议（unix socket + JSON Lines）：消息类型、状态快照、客户端
internal/ui/         Bubble Tea TUI（后端的纯客户端）：根模型 + 登录/歌单/歌曲页、主题、通用列表组件
```

## 前后端分离架构

- **后端 `molpe daemon`**（`internal/server`）掌管播放、队列、网易云接口、MPRIS 与配置/队列
  落盘，以 systemd --user 服务（`molpe.service`）形式按需运行：TUI 启动时若连不上 IPC socket
  则 `systemctl --user start molpe.service` 拉起（打包安装的单元位于
  `/usr/lib/systemd/user/`，缺失时自写 `~/.config/systemd/user/molpe.service` 指向当前
  可执行文件；不 enable 开机自启）。systemd 不可用时报错并提示手动运行 `molpe daemon`。
- **前端 `molpe`**（`internal/ui`）只掌管界面与交互：通过 unix socket
  （`$XDG_RUNTIME_DIR/molpe/ipc.sock`，回退 `$XDG_CACHE_HOME/molpe/`）上的 JSON Lines
  协议接收状态快照、发送命令；渲染层（theme.go/view.go）不变。同时只允许一个前端连接，
  重复启动会提示已有界面在运行。
- `q`/Ctrl+C 完全退出（通知后端停止播放并结束）；`Q` 转入后台（仅关闭 TUI 释放 shell，
  后端继续播放，仅通过 MPRIS 接受控制）；再次运行 `molpe` 即重连恢复界面。
- 后端稳态播放时无任何周期性定时器：唤醒源仅有 mpv IPC 事件、MPRIS D-Bus 消息、
  IPC 客户端连接与一次性定时器（歌曲间隔、二维码轮询）；播放位置用「锚点 + 墙钟外推」
  （仅在播放/暂停/切歌事件点向 mpv 查询一次），MPRIS Position 轮询纯内存计算，
  前端进度条/歌词也基于锚点本地外推。后端事件循环为单 goroutine actor，
  网络请求在 worker goroutine 执行、结果带序号回灌（沿用过期响应丢弃模式）。
- 配置文件由后端统一写回（音量退出时固化、主题切换即写）；前端只读取显示相关字段
  （theme、lyric_lines、各区块间距），避免双写互相覆盖。

界面约定：纯键盘操作（不为鼠标做额外设计）；默认主题为纯黑背景（#000000）。TUI 是后端
的纯客户端：交互层不持有 netease/player/queue/mpris 引用，状态来自 `ipc.State` 快照，
操作通过 IPC 命令下发。

独立播放页（`pagePlaying`）：选歌后进入，左侧为象限字符彩色专辑封面及下方滚动歌词，右侧为当前播放歌单；
`b`/Esc 返回浏览位置，`v` 进入或离开播放页。封面下载、缩略和最多 8 张图片的内存缓存
由前端表示层负责，按 URL 与序号丢弃过期结果；渲染代码位于 `view.go`，转换结果只在图片、
尺寸或主题背景变化时重建。封面缩略图最大 1024×1024，显示最多 96 列，单格用双颜色最小误差
拟合 2×2 像素结构。Kitty 图片能力由 `graphics.go` 主动协商，确认传输、Unicode 占位符
及真彩色后用虚拟图片放置；占位符布局仍由 `view.go` 渲染，图片数据通过 `tea.Raw` 发送。
终端确认接收前显示加载提示，能力不足、传输报错/超时及 tmux/screen 环境使用色块；可用
`MOLPE_COVER_MODE=blocks` 强制色块。仅删除本前端分配的图片 ID，迟到编码和响应按 ID 丢弃。
弹窗和浏览页通过隐藏占位符暂存已确认图片，恢复页面时复用，退出时释放。
网易云 CDN 封面请求附带 1024×1024 缩略参数，加载失败原因在封面位置显示。
窄窗口回退为歌词与列表纵向布局。

UI 分层约定（交互/渲染解耦）：

- 交互层（`ui.go`、`list.go`、`lyrics.go`、`queue_popup.go`、`login.go`、`theme_picker.go` 等）
  禁止使用 lipgloss，只维护状态与响应消息；`View()` 前先将 Model 收敛为纯数据快照
  `viewState`（`view.go`），列表项等切片直接引用不拷贝
- 渲染层（`theme.go`、`view.go`）是唯一允许 import lipgloss 的地方；`renderXxx` 为纯函数，
  只消费快照与 styles，不接触 netease/queue 等内部类型
- `default` 与 `ember` 主题通过 `go:embed` 编译进二进制，不写入配置目录；
  `$XDG_CONFIG_HOME/molpe/themes/*.json` 仅用于追加自定义主题（同名文件不覆盖内置主题）
- 自定义主题文件只能改配色（colors）、符号（glyphs）
  与弹窗边框样式（border：rounded/square/none 枚举），不能改布局、尺寸、动效或新增装饰元素；
  布局由代码固定，歌词行数等数值统一在 config.json；
  背景色由主题的 `colors.background` 提供（仅 "#rrggbb"），缺省或非法值回退纯黑；
  随附主题统一纯黑背景（#000000）
- 配色按明暗分级：faint（装饰线/阴影/远端歌词等最弱层）< muted（次要文本）< foreground（正文）；
  双强调色小剂量使用：accent 承载选中/播放/进度填充等主高亮，accent2 点缀品牌标记、
  进度热端、弹窗标题与按键名；error 仅用于错误
- 视觉语言为纯字符栅格：头部品牌行 + 整宽细分隔线（glyphs.rule）、列表为居中限宽
  （≤72 列）的等宽列网格（光标/序号/标记/主文本列/次文本列/右列，列宽取可见项最大值，
  主文本优先、次文本过窄整列舍弃；正文标题与列表块左缘对齐）、弹窗带一格微光字符阴影（░）、
  登录页二维码装框居中并带块状旋转帧（▖▘▝▗，150ms，仅登录页运行）；
  切歌后状态栏曲名逐字出现（24ms/字，尾部带光标块，出现后定时器彻底停止）
- 自定义主题与默认值逐字段合并（只需写出想覆盖的字段），缺失/损坏回退默认主题并提示；
  按 `t` 打开主题选择弹窗（合并内置主题并重新扫描扩展目录，重新选中即热重载），主题名随 config 落盘
- 新功能的扩展路径：新 msg + Update 分支（交互）→ viewState 加字段（快照）→
  renderXxx + 需要时 Theme 加 token（渲染）

模块名为 `molpe`，远程仓库 `git@github.com:Nk-YMZ/Molpe.git`（主分支 `main`）。播放队列位于 `internal/queue`，其余模块按需新增，不提前创建。

## 已知坑：网易云风控与接口通道

所有接口请求统一走 EAPI，由 `internal/netease` 以 req/v3 的 Chrome TLS 指纹发送
（标准 Go http.Client 的握手特征会被概率性拒绝/重置）。以下均为实测结论，改动接口层前先看：

- **设备身份必须是一套完整的真实客户端档案**：固定为 PC 客户端
  （`os=pc`、`appver=3.1.29.205117`、`osver=Microsoft-Windows-10-Professional-build-19045-64bit`、
  `channel=netease`）配桌面客户端 UA；设备 ID 首次生成后落盘复用（服务端按
  「设备 ID + 系统类型」登记设备）
- **头字段残缺的后果**：Cookie 里空值字段（如空 `appver`）排在 `MUSIC_U` 前面时，
  interface 域名认不出登录态；版本号残缺时播放地址的 Hi-Res 被标成 `lossless`
- **UA 与系统要配套**：`os=pc` 配手机端 UA 取播放地址返回 -460（网络环境存在风险）；
  Linux 客户端档案取播放地址被封顶在无损
- **二维码登录用 `type=3`**（桌面客户端；`1` 为网页端，手机会提示登录网页版）
- **续期只有走 EAPI 才换发新的 `MUSIC_U`**（网页端续期返回 200 但不换发），新凭据必须立即落盘
- **LinuxAPI 转发入口（`/api/linux/forward`）已下线**（各域名均 502），不要再用
- 入口域名按 `interfacepc` → `interface3` → `interface` → `music.163.com` 顺延：单个入口
  传输失败或返回非 JSON 时切换下一个，成功后保持使用

## 模块化与简洁性原则

- 模块清晰的单体结构：界面（TUI）、网易云接口、播放控制、播放队列、系统集成（MPRIS）、配置管理职责分离
- 只在确实需要隔离或测试的边界进行抽象；不建设插件系统或通用框架
- 不为可能永远不会出现的需求过度设计；不提前实现尚未需要的功能

## 编码、测试、性能与安全约定

- 实现简单、清晰，符合 Go 常见习惯；优先标准库和成熟依赖，控制依赖数量
- 控制后台活动（goroutine、定时器），重视功耗、CPU、内存及退出清理
- 核心播放与队列逻辑应易于单元测试（不依赖网络、外部进程）
- 界面层、服务接口、播放后端互不混杂
- 配置统一、可校验，为后续演进留出余地
- 妥善处理错误、异步任务和外部进程（尤其 mpv 子进程的生命周期与清理）
- 不记录、不提交登录凭据、Cookie 等敏感信息；敏感存储文件不得进入 Git
- 需要用户手动测试时，提醒用户使用根目录 `dev.sh`（改了后端代码用 `./dev.sh -r`）；
  该脚本测不到 systemd 自动拉起后端链路，且与正式版同跑时 MPRIS 归先启动者

## 已知问题（暂不处理，不影响使用）

- 歌曲间隔中连续快进/快退有概率弹出「mpv 命令失败」提示：疑似第二次跳转落在开播后
  文件仍在缓冲的窗口内，`set_property time-pos` 尚不可用（property unavailable），
  该次跳转被丢弃，播放本身不受影响（间隔中首次跳转走 loadfile start 原子定位，无此问题）。

## 当前开发环境（2026-09-19 检测）

- Go 1.27.1（linux/amd64），GOPATH=`/home/oracle/go`，GOPROXY=`proxy.golang.org,direct`
- Git 2.55.0
- mpv v0.41.0
- 用户级 D-Bus 可用：`DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus`，`dbus-send`、`busctl` 在位
- 桌面环境：Plasma（Wayland），满足 KDE 媒体组件集成前提
- Git 仓库已初始化，默认分支 `main`

## 已引入的依赖

- `charm.land/bubbletea/v2` v2.0.9、`charm.land/bubbles/v2` v2.2.1、`charm.land/lipgloss/v2` v2.0.6（TUI）
- `github.com/imroc/req/v3` v3.61.0（全部网易云接口的传输层：Chrome TLS 指纹模拟）
- `github.com/skip2/go-qrcode`（终端二维码字符画渲染）

注意：Bubble Tea v2 与 v1 差异较大，如 `View() tea.View`（用 `tea.NewView` 构造）、按键消息为 `tea.KeyPressMsg`。

## 尚未确认的依赖

- mpv 是否支持所有网易云播放地址的流媒体协议与 Cookie/Header 传参，仍需持续验证

## 当前状态

二维码登录已完成并可运行（二维码会话由后端持有：unikey 获取、每 2s 轮询、
凭据接收均在 daemon 内进行；前端只负责把二维码 URL 渲染为字符画）：

- 后端启动时与按 `r` 时确认登录态，前端依快照进入歌单页或登录页；
  查询失败（网络错误）保留现有登录态，不误判为未登录
- 未登录展示终端二维码（每 2s 轮询状态；800 过期 / 801 等待 / 802 待确认 / 803 成功）；
  确认未登录且无可用会话（无会话或已过期）时后端自动重建二维码；
  服务端明确拒绝（如风控）时停止轮询，按 `r` 重试
- `q`/Ctrl+C 完全退出，`Q` 转入后台
- 登录凭据与设备 ID 持久化到 `$XDG_DATA_HOME/molpe/session.json`（0600，原子写入）；
  旧版 `cookies` 文件首次启动自动迁移后删除
- 续期后台自动完成：已登录且距上次续期检查满 24 小时，启动或按 `r` 时调用一次续期，
  服务端换发的新凭据立即落盘，无需重新扫码；登录态变化、续期结果与入口切换记入后端日志
  （systemd 日志或 dev 的 daemon.log），不含凭据值

歌单浏览已实现：

- 登录后展示用户创建（✎）与收藏（♥）的歌单列表
- j/k/↑/↓ 移动，g/G 顶部/底部，enter 进入歌单查看歌曲，b/esc 返回
- 歌曲列表展示 歌名 - 艺术家 与时长（歌单详情一次取全；超过 1000 首的歌单，缺的详情用歌曲详情接口分批补齐）
- `r` 为全局刷新（自救入口，任何页面可用）：后端催动等待中的网络重试、补拉缺失歌词、
  重新确认登录态（未登录则重建二维码）并推送全量快照，前端重拉歌单列表与当前歌单歌曲；
  幂等，不中断播放与队列

基础播放与播放队列已实现：

- 歌曲页 enter 播放，space 播放/暂停；]/[ 下一首/上一首；←/→ 快退/快进（步进秒数见配置
  `seek_step`；越过开头钳制到 0 从头播放，不切上一首；越过末尾由 mpv 自然播完进入下一首；
  暂停中跳转保持暂停；歌曲间隔中跳转 = 取消间隔立即开播并从目标位置开始，多次按键偏移累计）；
  n 加入“下一首播放”队列；
  m 在顺序/列表循环/随机间切换；+/- 调整音量；b/esc 返回；
  底部状态栏显示当前曲目（含歌单内位置 `(X/Y)`）、音质、播放模式、音量与待播数量
- l 打开播放队列弹窗（`internal/ui/queue_popup.go`）：历史记录/正在播放/下一首播放/
  歌单后续分区展示，当前曲目锚定窗口中央，限高滚动；delete/Ctrl+d 删除选中条目
  （删除当前曲自动跳转下一首），l/b/esc 关闭；随机模式不显示歌单后续
- 切歌（点歌/上一首/下一首/弹窗删除当前曲）一律解除暂停自动开播；
  开播时暂停意图以 loadfile 文件级选项（pause=yes/no）与加载原子生效——加载后单独
  set_property pause 会与 mpv 打开文件竞争、概率性返回空错误，且不受上一曲遗留的
  全局暂停状态影响

歌词显示已实现（`internal/ui/lyrics.go`、`internal/netease/lyrics.go`）：

- 歌词区固定在正文与状态栏之间，全局常驻；当前句居中高亮，上下各半，开头结尾留空；
  其余句按与当前句的距离从前景色逐行渐变到微光色（渐变表由主题色预计算 16 档，
  按距离取档，随歌词行数自适应；主题色无法解析时回退前景/微光两档）；
  第一句未开始（前奏）时按第一句居中排版但不高亮，避免整区位置跳变；歌词文本水平居中于窗口

播放进度条已实现（`internal/ui/playback.go` + 渲染层 `renderProgress`）：

- 进度条固定在歌词区与状态栏之间，格式 `mm:ss ████░░░░ mm:ss`，宽度随窗口自适应，
  窄终端（<22 列）退化为纯时间文本；有正在播放的曲目即常显（切歌时位置归零、
  由新曲目元数据时长立即重绘），仅无播放时整行留空，保持栅格稳定
- 已播放/空余部分为主题符号（progress_fill/progress_empty），颜色取 accent/faint；
  已播放部分最后一格为"热端"：progress_head 非空时用该符号、否则沿用填充符，颜色取 accent2
- 刷新为 1Hz 按需定时（`scheduleProgressTick`），仅播放中运行；暂停、待播、无播放时
  完全停止；定时器带序号（progressSeq）丢弃暂停/切歌后的残留定时器

整体布局（自上而下，代码固定）：头部（左品牌标记 `▞ 木末 molpe`，右模式·音质·音量微光信息）→
整宽分隔线 → 正文（歌曲页带 `▍ 歌单名 + 曲目数` 标题行）→ 歌词区 → 进度条 →
状态栏（播放图标 + 曲目 + 位置 + 待播数，次要信息已移至头部右侧）→ 帮助行（自绘，按键 accent2 +
说明 faint，宽度不足时从尾部舍弃条目；不再使用 bubbles/help）。
栅格锚定：正文区固定高度（总高 - chromeFixed(6) - 歌词行数 - 各区块间距），超出截断、不足补空行，
底部区块（歌词/进度/状态/帮助）恒定锚定在屏幕底部，不随正文内容多少浮动；
登录页二维码只补不截（截断将无法扫描）；加载/错误提示在正文区水平居中。
- 歌词走 EAPI `song/lyric`，返回 LRC 文本（每句带 `[mm:ss.xx]` 时间戳），
  翻译按相同时间戳并入原文行；`parseLRC`/`mergeTranslation`/`lyricLineAt` 为纯函数，附单测
- 滚动采用按需定时（`scheduleLyricTick`）：在下一句歌词到来时刻唤醒一次并重新校位，
  暂停、无歌词、最后一句后完全停止；定时器带序号（lyricSeq）防止暂停/切歌后残留过期定时器
- 切歌清空歌词并异步拉取（按歌曲 ID 丢弃过期响应）；每次位置快照和歌词更新都会立即校位并重建下一句定时；列表高度扣除歌词区行数
- 快捷键集中在 `internal/ui` 的 `defaultKeyMap()`（Model.keys 字段），
  为后续配置文件自定义预留；状态栏操作提示约 3 秒后自动恢复为播放信息
- 配置项（`config.json`）：`quality` 音质、`auto_play` 启动自动开播（默认 false，恢复为待播）、
  `volume` 音量（0-100，缺省 100，退出时统一固化回配置文件，运行期间不写盘）、`volume_step` 调节步进（默认 5）、
  `seek_step` 快退/快步进秒数（默认 5，范围 1-60）、
  `lyric_translation` 歌词是否含翻译（默认 true）、`lyric_lines` 歌词显示总行数（默认 5，范围 1-15）、
  `lyric_gap_above`/`lyric_gap_below` 歌词区与上方正文、下方进度条之间的空行数（默认均为 1，范围 0-10，0 即紧凑）、
  `playback_gap_below` 播放信息块（进度条 + 当前歌曲信息）与操作帮助行之间的空行数（默认 1，范围 0-10）、
  `random_no_repeat` 随机播放回避窗口（默认 1，范围 0-100；0 为完全随机，超过歌单长度自动收敛，修改后重启生效）、
  `song_gap` 相邻两首歌之间的静默间隔秒数（默认 0 连播，范围 0-600；间隔中下一首呈待播暂停状态，
  到期自动开播，播放键跳过等待立即开播，切歌/点歌取消间隔直接开播目标曲，修改后重启生效）、
  `theme` 主题名（默认 `default`；内置 `default`/`ember`，其他名称对应扩展目录 themes/<name>.json）
- `config.json` 不存在时生成包含全部配置项、显式默认值与 `_说明` 对象的合法 JSON 模板；
  `_说明` 逐项写明用途和合法取值，读取时自动忽略，后续保存配置时继续保留
- 队列核心在 `internal/queue`（纯逻辑、可单测，不依赖网络与外部进程）：
  - 顺序/列表循环/随机三种模式；随机在歌单内等概率选取，但不与最近
    `random_no_repeat` 首已播放且属于当前歌单的歌曲重复（按歌曲 ID 去重，
    窗口自动收敛为 min(n, 歌单长度-1)，单曲歌单重复播放；0 为完全随机）
  - 历史队列严格记录实际播放顺序（默认上限 100 首，跨歌单保留），
    上一首/下一首先沿历史前后移动，再消费“下一首播放”队列，最后按模式选取
  - “下一首播放”队列按添加时间 FIFO，任何模式下优先级最高；手动切歌/切歌单时保留
  - 行为参数集中在 `queue.Options`（如 HistoryLimit），为配置化预留
  - 队列快照（歌单/历史/位置/下一首队列/模式）持久化到 `$XDG_DATA_HOME/molpe/queue.json`，
    每次变动即写入；启动时恢复，上次播放的歌曲恢复为待播（暂停）状态，按 space 或桌面播放键开始
  - 支持从历史/下一首队列/歌单删除条目（RemoveHistory/RemoveNextUp/RemovePlaylist/RemoveCurrent）；
    当前曲为显式字段（持有副本），RemoveCurrent 保留歌单位置锚点以保证 Next 从原位置之后继续
- 健壮性：网易云请求统一 15s 超时（含入口顺延），业务错误优先带出服务端的提示文字（如风控原因）；
  播放地址请求带递增序号、歌单响应带歌单 ID，过期响应丢弃；
  后端对 SIGTERM 等信号兜底清理 mpv/D-Bus/IPC socket；配置文件损坏时以默认配置运行并提示，
  且该次运行退出不写回
- 弱网/断网：点歌/切歌立即生效（旧曲同时静音），地址拉取期间为加载中状态（快照 `loading`
  字段：位置冻结在 0、MPRIS 报暂停、状态栏显示“加载中”，不产生虚假的播放中进度）；
  加载中按播放/暂停键只翻转播放意图位，地址就绪后按意图开播；
  拉取地址或加载播放器失败时，当前曲收敛为待播（暂停）状态，
  界面/MPRIS/队列三者一致（快照 `net_retry` 字段驱动状态栏“等待网络”提示）；按 2/5/10/20/30s
  退避自动重试直到成功或用户切歌（重试本身即网络探测，恢复后自动开播并提示）；
  等待期间按播放键（前端 space 或桌面播放键）立即重试，桌面暂停/停止键放弃自动恢复；
  前端在连接中断后自动重连（15s 上限，覆盖 systemd 拉起等后端重启场景），重连失败才退出；
  歌单列表/歌曲拉取失败后前端每 5s 自动重试直到成功（重试即网络探测；离开歌曲页后不再
  后台重试，重新进入触发全新拉取）；歌词拉取失败由后端重试（5s 间隔、上限 3 次）；
  服务端推送的一次性提示（含错误）约 3 秒自动消失，常驻状态一律由快照字段驱动
- mpv 故障感知：`end-file reason=error`（流中断、CDN 不可达）与进程异常退出均收敛进
  上述待播重试管道（自动重建播放器恢复播放）；主动切歌/停止产生的 stop/redirect 事件不上报，
  加载中/已暂停/重试中的旧流事件丢弃；已暂停时进程退出仅提示，下次播放时重建
- mpv 通过独立 IPC 长连接监听 `end-file`（仅 reason=eof）实现自然播完自动连播
- 播放地址走 EAPI 且使用完整的 PC 客户端档案，接口等级与实际文件一致
  （网页端通道与残缺设备头都会把 Hi-Res 标成 lossless）；未登录时不发请求
- 音质从面向用户的 `$XDG_CONFIG_HOME/molpe/config.json` 读取，支持
  `standard`、`higher`、`exhigh`、`lossless`、`hires`
- 运行期间按 `a` 打开音质选择弹窗；后端统一保存偏好并按原进度和暂停状态重新取流，队列和历史保持稳定；手动修改配置文件后重启生效
- 界面显示的音质以接口返回的等级为准，不再按 mpv 解码参数校正（接口层固定完整 PC 客户端档案后
  等级已与实际文件一致）；音质弹窗另展示 mpv 解码参数（编码、采样率、样本格式）供人工核对；
  mpv 的加载完成/跳转恢复事件同时用于按实际位置校准进度锚点（`handlePlaybackUpdate`），
  这一步与音质显示无关，不随解码参数的增删而移除
- 完全退出（`q` 或 `systemctl --user stop molpe`）时后端关闭 mpv 子进程并清理 IPC socket

MPRIS 桌面集成已实现（总线名 `org.mpris.MediaPlayer2.molpe`）：

- 向系统暴露元数据（标题/艺术家/专辑/时长/封面 `mpris:artUrl`）与播放状态，
  KDE 媒体组件可正常显示封面并控制
- 接收系统媒体控制（Play/Pause/PlayPause/Stop/Next/Previous，切歌走队列逻辑）
- 进度跳转（Seek 相对偏移 / SetPosition 绝对定位，KDE 媒体组件进度条可拖动）：跳转后锚点立即
  对齐并发射 Seeked 信号；`CanSeek` 动态联动（仅存在已加载音频流时为 true，加载中/待播重试/
  歌曲间隔中为 false）；SetPosition 校验 TrackId 匹配当前曲目
- D-Bus 不可用时降级运行，不影响主体功能

Arch Linux 打包：

- 版本从 Git 标签 `v<版本>` 发布，根目录 `PKGBUILD` 从对应标签构建源码包
- 软件包安装可执行文件到 `/usr/bin/molpe`、systemd 用户单元到
  `/usr/lib/systemd/user/molpe.service`（仓库根目录 `molpe.service`），运行时依赖 `glibc` 与 `mpv`
- GitHub Release 附带 `molpe-<版本>-<pkgrel>-x86_64.pkg.tar.zst`；本地产物放在忽略提交的 `dist/`
- AUR 预编译包名为 `molpe-bin`，仅从 GitHub Release 下载产物，安装后的启动命令仍为 `molpe`；
  AUR 仓库克隆为项目根目录下的嵌套仓库 `molpe-bin/`（已 gitignore，独立提交推送）
- 本地打包必须保持仓库干净：`mkdir -p /tmp/molpe-build/build /tmp/molpe-build/srcdest &&
  BUILDDIR=/tmp/molpe-build/build SRCDEST=/tmp/molpe-build/srcdest PKGDEST=dist makepkg -f`
  （BUILDDIR 与 SRCDEST 必须是不同子目录，相同路径会导致源码缓存与构建目录冲突），
  不得在仓库根目录裸跑 makepkg（会留下 src/、pkg/、molpe/ 杂物）

