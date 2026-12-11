# AGENTS.md — 木末（Molpe）

Linux 终端里的网易云音乐 TUI 播放器；macOS 的适配独立进行（见「平台策略」）。本文件只记录顶层的
组成部分、它们之间的约定和项目原则；实现细节看对应源码注释，改动的原因与过程看提交说明。

## 定位与原则

- 功能克制：登录、歌单（在线与本地）、播放与队列、歌词、MPRIS 桌面集成、主题与音质，不复刻完整客户端。
  用户可见的功能与按键见 README。
- 轻量、低占用、续航优先，且不以牺牲体验为代价。保证续航是后端在后台模式（前端已关）下的任务：
  除播放本身外不留任何周期性活动，稳态唤醒只有 mpv 事件、D-Bus 消息、IPC 连接与一次性定时器，
  新增后端功能不得引入轮询。前端为了美观可以多占一些资源，但别过分：刷新同样按需定时、暂停即停。
  这也是前后端分离的意义。
- 简单的单体：模块职责分离，只在确需隔离或测试的边界抽象；不建框架，不为尚未出现的需求预留设计。
  优先标准库，控制依赖数量（直接依赖见 `go.mod`）。
- 安全：登录凭据不进 Git、不写日志；会话文件 0600 原子写入。
- 可测：队列、歌词解析、加解密等纯逻辑必须有单测，且不依赖网络与外部进程。

## 仓库地图

源码是一个整体，模块名 `molpe`：

| 路径 | 职责 |
| --- | --- |
| `main.go` | 入口与子命令分发：`molpe`（前端）/ `molpe daemon`（后端） |
| `internal/server/` | 后端：单事件循环，聚合播放、队列、接口、MPRIS，向前端提供 IPC |
| `internal/ipc/` | 前后端协议：消息类型、状态快照 `State`、客户端 |
| `internal/queue/` | 播放队列（纯逻辑） |
| `internal/player/` | mpv 子进程与 JSON IPC |
| `internal/netease/` | 网易云接口：EAPI 加解密、会话、登录、歌单、歌词、播放地址；请求出口被动记录连通性 |
| `internal/library/` | 本地曲库：目录扫描为歌单，读取 FLAC 标签、时长、歌词与封面；只读文件系统 |
| `internal/mpris/` | MPRIS2 D-Bus 服务 |
| `internal/config/` | XDG 目录与 `config.json` |
| `internal/ui/` | TUI：壳（`ui.go`：连接、共享播放状态、页面栈）、按键表（`keys.go`）、弹窗管线（`popup.go`）、各页面与弹窗（各配一个 `*_view.go` 渲染）、主题、列表控件、封面与终端图片 |
| `cmd/molpe-dl/`、`internal/downloader/` | 仓库内的独立小工具：把歌单下载为带标签、封面与歌词的本地 FLAC，复用 `netease` 的登录态与接口；不属于播放器本体，也不随包发布 |

依赖方向：`server` 聚合全部后端模块；歌曲、歌单、队列状态等数据类型定义在 `netease`/`queue`，
由 `ipc` 与 `ui` 共用；`ui` 不接触 `player`/`mpris`，除下载封面外不访问网络；`library` 只依赖
`netease` 的数据类型，`downloader` 复用其 FLAC 读取。

其余顶层内容：`dev.sh`（隔离开发环境）、`PKGBUILD`/`molpe.service`/`packaging/macos/`（打包）、
`README.md`（面向用户）、`docs/MACOS.md`（macOS 适配记录）。`dist/`、`molpe-bin/`（AUR 仓库）、
`research/` 在仓库目录内但不纳入版本管理。

## 运行拓扑

`molpe`（前端）⇄ `molpe daemon`（后端）⇄ mpv / D-Bus / 网易云接口。

### 启动与退出

- 前端先连 IPC socket（`$XDG_RUNTIME_DIR/molpe/ipc.sock`，无运行目录时回退 cache 目录）；连不上则
  `server.EnsureRunning()` 拉起后端并等待握手。拉起方式按平台分文件：Linux（`internal/server/systemd.go`）
  启动 `molpe.service`（软件包自带单元，缺失时自写用户级单元，不开机自启；systemd 不可用时提示手动运行
  `molpe daemon`）；macOS（`internal/server/start_darwin.go`）直接派生独立会话的后端进程。
- 后端用 socket 旁的锁文件防止同一环境下重复启动；同时只接一个前端，后来的连接收到 busy。
  `q`/Ctrl+C 让后端停止播放并退出；`Q` 只关前端，后端继续播放、仅受 MPRIS 控制；重开 `molpe` 即恢复。
- MPRIS 总线名 `org.mpris.MediaPlayer2.molpe` 全用户唯一，正式版与 dev 实例同跑时桌面只看得到先启动者。

### 前后端之间

- unix socket 上的 JSON Lines：后端推送全量快照 `ipc.State`、一次性提示与歌词；前端发送命令和
  带 ID 的数据请求。没有周期性同步：播放位置按快照中的锚点由前端本地外推，刷新定时器全部按需、
  带序号丢弃过期。
- 前端断线自动重连（上限 15s），失败才退出；后端重启后凭新快照恢复。
- 歌单页是入口页面，收到首份快照即进入，不等登录态确认。二维码会话只在前端进入登录页时创建，
  离开即取消；后端不在任何时刻自动弹出登录。
- 配置文件只由后端写（音量退出时固化，主题与音质切换即写）；前端只读显示相关字段。

### 后端与外部系统

- mpv：首次播放时启动、退出时关闭的子进程，经 JSON IPC 控制。暂停意图必须随 `loadfile` 的文件级
  选项原子生效，加载后再设 pause 会与 mpv 抢竞争。监听 `end-file`（播完连播、出错转入重试）与
  `file-loaded`/`playback-restart`（校准位置锚点）。
- MPRIS：暴露元数据与播放状态，接收媒体键/桌面组件的控制与进度跳转；D-Bus 不可用时降级运行。
- 网易云：只经 `internal/netease`，全部走 EAPI（约束见下文）。凭据与设备身份存
  `$XDG_DATA_HOME/molpe/session.json`；未登录不请求播放地址。

### 落盘文件

| 位置 | 内容 | 写入者 |
| --- | --- | --- |
| `$XDG_CONFIG_HOME/molpe/config.json` | 用户配置。首次运行生成带 `_说明` 的模板，全部配置项、默认值与范围以该文件和 `internal/config` 为准 | 后端 |
| `$XDG_CONFIG_HOME/molpe/themes/*.json` | 追加的自定义主题（内置主题编译在二进制里） | 用户手写 |
| `$XDG_DATA_HOME/molpe/session.json` | 登录凭据与设备身份（0600） | 后端 |
| `$XDG_DATA_HOME/molpe/queue.json` | 队列快照（含歌单身份），每次变动即写；重启后恢复为待播，前端据此直接回到所在歌单 | 后端 |
| `$XDG_CACHE_HOME/molpe/cover-*` | 本地歌曲当前封面的导出文件，只保留一张 | 后端 |
| `$XDG_RUNTIME_DIR/molpe/` | IPC socket 与锁文件 | 后端 |

可配置项：音质、音量与调节步进、快进步长、歌词行数/翻译/间距、随机回避窗口、歌曲间隔、启动自动播放、主题、本地歌单目录。

### 播放状态约定

界面、MPRIS 与队列三者在任何时刻必须一致，以下规则跨越前后端：

- 任何切歌（点歌、上一首/下一首、删除当前曲）都解除暂停自动开播；切音质则按原进度和暂停意图重载。
- 播放位置用「锚点 + 墙钟外推」：只在播放/暂停/切歌事件点向 mpv 查询，加载完成与跳转恢复后各校准一次。
- 加载中（拉播放地址，或已交给 mpv 但它尚未确认加载完成）、歌曲间隔、待播重试（网络失败）
  三种中间状态对外统一表现为暂停、位置冻结；播放键的语义分别是翻转播放意图、跳过间隔、立即重试。
  失败按 2/5/10/20/30s 退避自动重试，直到成功或切歌。
- mpv 打开新流是异步的，`loadfile` 被接受不等于在放：后端在它报告加载完成（file-loaded）之前保持
  加载中，期间它的错误事件照常进入重试；打开超过 15s 也按播放失败重试并重新取地址（接口通了而
  音频 CDN 不通时就会这样，mpv 自身要到 network-timeout 的 60s 才认输）。
- 异步结果与定时器一律带序号或 ID，过期即丢，快速连续操作下以后发的为准。
- 常驻状态只由快照字段驱动；后端推送的提示约 3 秒自动消失。
- 队列：历史严格记录实际播放顺序，上一首/下一首先沿历史移动；“下一首播放”队列在任何模式下优先级最高，
  手动切歌不清空；随机为歌单内等概率并回避最近 N 首。规则与参数见 `internal/queue` 包注释。
- 音质以接口返回的等级为准；切歌取址期间新曲等级未知，界面沿用最近一次的等级，不回退到偏好。

## 网易云接口约束

全部走 EAPI，以固定、完整的 PC 客户端档案请求，经 req/v3 模拟 Chrome TLS 指纹（标准库 HTTP 客户端
会被风控拒绝）。以下是实测得出的硬约束，改动 `internal/netease` 前先看；常量与原因见该包注释。

- 传输层只用 HTTP/1.1：Chrome 指纹在 ALPN 里报 h2，会协商出 HTTP/2，同一入口的所有请求复用一条
  长连接，网络变化后它失效却回收不掉，请求会排在上面等到超时。ALPN 改成只报 http/1.1（ALPN 取值
  不属于 JA3 指纹范畴）；库自带的 ForceHTTP1 不改 ALPN，单用会把 h2 应答按 HTTP/1.1 解析。
- 不复用空闲超过 3 秒的连接，每个请求事实上各用一条连接：失效的 keep-alive 连接会把请求吞到超时，
  断网与恢复后的第一次请求都要白挂满整个预算。单次请求共 15s，单个入口的连接阶段限时 4s。
- 判定「连不上」只看有没有拿到响应，不细分错误类型：经本地代理/VPN（TUN）出网时，断网的表现是
  秒级 EOF 或复位而不是拨号错误。连续两个入口拿不到响应即判定为网络不可用，不再试剩下的入口。

- 设备档案、UA 与 Cookie 字段必须成套且完整：字段残缺会认不出登录态、把 Hi-Res 标成 lossless；
  `os=pc` 配手机 UA 取播放地址返回 -460。设备 ID 首次生成后落盘复用。
- 二维码登录用 `type=3`（桌面客户端）。续期只有 EAPI 通道会换发新 `MUSIC_U`，新凭据必须立即落盘。
- 入口域名按 `interfacepc` → `interface3` → `interface` → `music.163.com` 顺延，成功后保持。
  LinuxAPI 转发入口已下线，不要再用。
- 单次请求（含入口顺延）15s 超时；业务错误优先显示服务端的提示文字。

## 网络与离线

一句话：不发请求就没有网络活动；数据拉取失败不自动重试；`r` 是唯一的主动探测。

- 连通性被动判定：所有接口请求经 `netease` 的同一出口，一次调用里连续两个入口拿不到响应即标记
  「网络不可用」，任一成功即清除；随快照下发给前端并附带在数据响应里。不做主动探测、不区分断网
  与网易云不可达。登录态与连通性是两个独立维度，页面的行为由二者组合决定：离线只有本地歌单，
  在线未登录为本地歌单加登录入口，在线已登录为全部。
- 页面在进入、返回、登录态或连通性结论变化时各拉取一次，在线时按 `r` 也重拉；没有周期性刷新。
  拉取失败保留已有内容并显示一行原因，不自动重试。已标记离线时数据请求不再发注定失败的在线
  请求，立即按离线应答并在后台发起一次登录态探测；离线时按 `r` 也只是探测。探测成功即清除标记，
  快照翻转后栈里各页自动重拉。
- 保留的自动重试只有播放失败的退避（2/5/10/20/30s，直到成功或切歌），它是网络恢复后自动续播的
  保证；歌词重试有次数上限。二维码轮询只在登录页开着期间运行；登录态确认进行中时不重复发起。
- 本地歌曲（`Song.Path` 非空）全程不访问网络，等级、封面、歌词都从文件读。本地文件打不开不区分
  原因，统一处理：提示、跳到下一首、后台重扫目录刷新队列并通知页面重拉，连续 3 首失败停止自动跳过。

## 界面约定

- 纯键盘操作，默认纯黑背景，按键只在 `internal/ui/keys.go` 定义一次（`defaultKeyMap`），底部帮助行
  `helpLine` 与 `?` 弹窗的登记表 `helpGroups` 都引用它。布局由代码固定，歌词行数、区块间距等数值在 config.json。
- 基于 Bubble Tea v2（导入路径 `charm.land/...`，`View()` 返回 `tea.View`，按键消息 `tea.KeyPressMsg`），与 v1 差异大。
- 分层：壳 `ui.go` 持有连接、共享的播放状态与定时器、封面、弹窗、全局按键与页面栈（进下一级 `push`、返回 `pop`）；
  每个页面一个文件（`playlists.go`/`songs.go`/`login.go`）实现 `screen` 接口，只管自己的数据、按键与正文。
  交互层不得使用 lipgloss，`View()` 前收敛为纯数据快照 `viewState`；渲染层（`theme.go` 与各 `*_view.go`）
  是唯一 import lipgloss 的地方，`renderXxx` 均为纯函数。新增页面的路径固定：页面文件 + 对应 `*_view.go`，
  在父页面的按键处理里 `push`。
- 弹窗走 `popup.go` 的 `popup` 接口：各弹窗只管打开前的准备、自己的按键、可见高度与快照；开关、互斥、
  `esc`/`b` 关闭与分发由壳统一处理，`popups()` 是登记处，触发键再按即关。弹窗只拦自己的键，其余照常走
  全局键，页面键在弹窗打开时不响应。渲染上外框 `popupFrame` 共用，列表类弹窗共用 `listPopupView`，
  其余各写一个正文 `render`；弹窗居中于帮助行以上，底部帮助行在任何页面、任何弹窗下都是同一行，
  不按宽度裁剪。新增弹窗的路径固定：实现接口的文件 + 对应 `*_view.go`，`popups()` 登记。
- 主题只开放配色、符号与弹窗边框样式，不能改布局、尺寸与动效。配色按 faint < muted < foreground 分级，
  accent / accent2 两个强调色小剂量使用，error 只用于错误。自定义主题与默认值逐字段合并，损坏时回退并提示。
- 底部播放信息块固定三行：音符舞台（主题 `notes` 的一撮音符在播放中上下跳动，暂停即静止）、
  歌名行（右侧右对齐已播 / 总长）、整宽细线进度线（主题 `progress_*` 字形）。
- 封面与终端图片（Kitty 协商、色块回退、`MOLPE_COVER_MODE`）在前端表示层，见 `internal/ui/cover.go`、`graphics.go`。
- 刷新都是按需的一次性定时器（歌词下一句、播放节拍 200ms——进度线与音符动画共用、曲名逐字出现），
  暂停或切歌即停，没有常驻轮询。

## 开发与测试

- 手动测试用 `./dev.sh`：在独立的 XDG 目录（默认 `/tmp/molpe-dev`，`MOLPE_DEV_ROOT` 可改）构建并启动后端，
  再连前端，不影响已安装的正式版。首次运行继承正式版的配置、主题与登录凭据（`--no-inherit` 可禁止）。
  后端日志：dev 环境在该目录的 `daemon.log`，正式版看 `journalctl --user -u molpe.service`。
  改了后端代码用 `./dev.sh -r` 重启后端。该脚本绕过 systemd，测不到自动拉起链路。
- `go test ./...`：纯逻辑单测处处可跑；`player`/`server` 的集成测试需要 mpv，个别还需 ffmpeg；
  `mpris` 集成测试需要会话 D-Bus，且总线名被运行中的实例占用时会失败，跑之前先 `systemctl --user stop molpe`。
- 访问真实接口的联调测试需设置 `MOLPE_LIVE_SESSION` 指向会话文件（见 `internal/netease/live_test.go`），
  默认跳过，不改动原文件。
- 提交前过 `gofmt` 与 `go vet`；涉并发的包跑 `-race`。

## 构建与发布

- `go build`，工具链版本见 `go.mod`。运行时依赖 mpv；无 systemd 可手动运行 `molpe daemon`，
  无 D-Bus 只缺桌面集成。
- 版本来自 Git 标签 `v<版本>`。根目录 `PKGBUILD` 从对应标签构建 `molpe-<版本>-<pkgrel>-x86_64.pkg.tar.zst`，
  安装 `/usr/bin/molpe` 与 `/usr/lib/systemd/user/molpe.service`；GitHub Release 附带该包；
  AUR 的 `molpe-bin` 只从 Release 下载产物，其仓库是根目录下的嵌套仓库 `molpe-bin/`，独立提交推送。
- 本地打包不得在仓库根目录裸跑 makepkg，必须：
  `mkdir -p /tmp/molpe-build/{build,srcdest} && BUILDDIR=/tmp/molpe-build/build SRCDEST=/tmp/molpe-build/srcdest PKGDEST=dist makepkg -f`
- macOS 包由 `packaging/macos/build.py` 构建，见 `docs/MACOS.md`。
- 下载工具单独构建：`go build -o molpe-dl ./cmd/molpe-dl`，用法见其包注释与 README「开发」一节。

## 平台策略

- 主开发与验证环境是 Linux（Arch + kitty）。macOS 的适配独立进行，现状与记录见 `docs/MACOS.md`，
  打包在 `packaging/macos/`，本文不展开。
- 绝大部分代码两平台共用。改公共代码时直接改，不必区分平台；平台差异不要以条件判断混进公共逻辑。
- 确因系统而异的路径用平台文件隔离，公共层只依赖平台无关的入口。目前只有后端拉起方式一处：
  `EnsureRunning` 在 Linux 由 `internal/server/systemd.go`（`!darwin`）走 systemd --user，
  在 macOS 由 `start_darwin.go` 直接派生后端进程。新增此类差异时沿用这个方式，为新平台留好扩展点。
- 一侧的改动若涉及公共接口（IPC 协议、`EnsureRunning` 这类平台入口、配置文件格式），需要同步另一侧；
  只改实现则不需要。

## 已知问题

- 歌曲间隔中连续快进/快退有概率弹出「mpv 命令失败」：第二次跳转落在开播后的缓冲窗口内被 mpv 丢弃，
  播放不受影响，暂不处理。
- mpv 对网易云各类播放地址（协议、Cookie/Header 传参）的支持范围未经系统验证，遇到再查。
