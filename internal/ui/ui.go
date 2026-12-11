// Package ui 提供基于 Bubble Tea 的终端界面。
//
// 界面是播放守护进程（molpe daemon）的纯客户端：不直接持有网易云接口、
// 播放器、队列与 MPRIS 资源，一切播放状态来自后端推送的 ipc.State 快照，
// 一切操作通过 IPC 命令发给后端。播放位置等连续变化的量由快照中的位置
// 锚点本地外推，不向后端周期轮询。
//
// 结构上分为壳与页面：壳（本文件）持有连接、共享的播放状态与定时器、封面、
// 弹窗、全局按键、底部帮助行与外层栅格，并维护一个页面栈表达层级（进下一级 push、返回 pop）；
// 每个页面一个文件（playlists.go / songs.go / login.go），只管自己的数据、按键与正文。
// 按键表在 keys.go，弹窗的壳层管线在 popup.go。渲染统一在 *_view.go，是唯一 import lipgloss 的地方。
package ui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/config"
	"molpe/internal/ipc"
	"molpe/internal/netease"
	"molpe/internal/queue"
)

// screen 是正文区的一个页面。壳只通过这组方法与页面交互，不关心具体是哪个页面；
// 页面通过 *Model 读写壳持有的共享状态（按键表、播放快照、封面、提示等）。
type screen interface {
	// update 处理壳没有消费的消息：页面按键、自己发起的请求结果与定时器、窗口尺寸。
	update(m *Model, msg tea.Msg) tea.Cmd
	// stateApplied 在每次后端状态快照应用完毕后调用，页面据此跟随播放状态
	// （如光标定位到当前曲、刷新二维码）。
	stateApplied(m *Model, prev, cur ipc.State) tea.Cmd
	// reload 重拉页面自己的数据（全局刷新与重连后）。
	reload(m *Model) tea.Cmd
	// body 产出正文区快照。
	body(m *Model) bodyView
	// embedsCover 报告页面是否在正文内画封面与歌词：外层歌词区随之收起，
	// 封面下载与终端图片传输随之启用。
	embedsCover() bool
}

// checkingScreen 是入口页面：等待后端的首份快照，没有任何交互。
type checkingScreen struct{}

func (checkingScreen) update(*Model, tea.Msg) tea.Cmd                    { return nil }
func (checkingScreen) stateApplied(*Model, ipc.State, ipc.State) tea.Cmd { return nil }
func (checkingScreen) reload(*Model) tea.Cmd                             { return nil }
func (checkingScreen) body(*Model) bodyView {
	return bodyView{kind: bodyNotice, notice: "正在连接播放服务…"}
}
func (checkingScreen) embedsCover() bool { return false }

// current 返回栈顶页面。
func (m *Model) current() screen {
	return m.stack[len(m.stack)-1]
}

// push 进入下一级页面。新页面立刻得知当前窗口尺寸（与真实 resize 走同一条路），
// 不必等下一次窗口变化才排好列表高度。
func (m *Model) push(s screen) {
	m.stack = append(m.stack, s)
	s.update(m, tea.WindowSizeMsg{Width: m.width, Height: m.height})
}

// pop 返回上一级页面并让它重拉数据：用户切换到的每个页面看到的都是最新状态。
func (m *Model) pop() tea.Cmd {
	m.stack = m.stack[:len(m.stack)-1]
	if len(m.stack) == 0 {
		return nil
	}
	return m.current().reload(m)
}

// show 把页面设为唯一的根页面（入口页面流转用）。
func (m *Model) show(s screen) {
	m.stack = nil
	m.push(s)
}

// broadcast 把消息交给栈里的每一页（自底向上），汇集各自的 Cmd。页面只处理属于自己的
// 消息类型，互不干扰；必须遍历整条栈而不能只给栈顶——下层页面的拉取结果与重试定时器
// 可能在用户已经进入下一级之后才到。
func (m *Model) broadcast(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	for _, s := range m.stack {
		cmds = append(cmds, s.update(m, msg))
	}
	return tea.Batch(cmds...)
}

// atEntry 报告当前是否处于入口页面（等待后端首份快照）：此时没有可控制的播放。
func (m *Model) atEntry() bool {
	_, ok := m.current().(checkingScreen)
	return ok
}

// connectionSettled 报告两次快照之间是否出现了需要页面重拉的变化：登录态确认完成、
// 登录成功或失效、网络恢复。这些结论只能由请求结果得出，得出时栈里各页重拉一次。
// 网络断开不触发：发现断开的那一页已经拿到了失败结果，其余页面在切换到时自会重拉。
func connectionSettled(prev, cur ipc.State) bool {
	return prev.Checked != cur.Checked || (prev.Offline && !cur.Offline) ||
		(prev.Account == nil) != (cur.Account == nil)
}

// onLogin 报告当前是否在登录页。
func (m *Model) onLogin() bool {
	_, ok := m.current().(*loginScreen)
	return ok
}

// Model 是 TUI 的根模型（壳）。
type Model struct {
	srv  *ipc.Client
	dirs config.Dirs

	theme     Theme
	themeName string // 当前主题名（对应 themes/<name>.json）
	sty       styles
	keys      keyMap

	stack         []screen      // 页面栈：栈底为入口页面，进下一级 push、返回 pop
	helpPopup     helpPopup     // 快捷键说明弹窗（开关与分发经 popup 接口，见 popup.go）
	queuePopup    queuePopup    // 播放队列弹窗（开关与分发经 popup 接口，见 popup.go）
	themePicker   themePicker   // 主题选择弹窗
	qualityPicker qualityPicker // 音质选择弹窗
	cover         coverModel
	graphics      graphicsModel

	st        ipc.State // 最新服务端状态快照
	stAt      time.Time // 快照接收时刻（播放位置本地外推的基准）
	lastLevel string    // 最近一次后端报告的实际音质等级；切歌取址期间沿用，避免头部闪动

	lyrics      []netease.LyricLine // 当前曲目歌词（按时间排序）
	lyricSongID int64               // 歌词所属歌曲 ID
	lyricCur    int                 // 当前歌词行下标，-1 表示尚未到第一句

	lyricLines       int // 歌词显示总行数（配置 lyric_lines）
	lyricGapAbove    int // 歌词区与正文区之间的空行数（配置 lyric_gap_above）
	lyricGapBelow    int // 歌词区与歌曲信息之间的空行数（配置 lyric_gap_below）
	playbackGapBelow int // 播放信息块与操作帮助行之间的空行数（配置 playback_gap_below）
	volumeStep       int // 音量调节步进百分比（配置 volume_step）
	seekStep         int // 快退/快步进秒数（配置 seek_step）

	lyricTicking bool // 歌词滚动定时器是否在运行
	lyricSeq     int  // 定时器序号，用于丢弃暂停/切歌后残留的过期定时器
	playTicking  bool // 播放节拍定时器（进度线 + 音符动画）是否在运行
	playSeq      int  // 定时器序号，用于丢弃暂停/切歌后残留的过期定时器
	beat         int  // 播放节拍序号，作为音符动画的帧

	revealTarget  []rune // 逐字出现的目标文本（切歌后的“歌名 - 艺术家”）
	revealN       int    // 已出现的字符数
	revealSeq     int    // 定时器序号，用于丢弃切歌后残留的过期定时器
	revealTicking bool   // 逐字出现定时器是否在运行

	errNote   string // 状态栏常驻错误提示（配置/主题加载失败）
	note      string // 状态栏一次性提示（含服务端推送的失败原因），到期自动清除
	noteIsErr bool   // note 是否为错误提示（按错误样式展示）
	noteID    int    // 提示序号，防止过期定时器误清更新的提示

	serverGone   bool // 与后端的连接已断开且重连失败
	reconnecting bool // 连接中断，正在尝试重连（后端可能在自动重启）

	width  int
	height int

	initCmd tea.Cmd // 由初始状态快照决定的启动命令（定时器等）
}

// New 创建根模型。st 为握手时后端推送的首份状态快照；
// cfgErr 非空表示配置加载失败，将以默认配置运行并在状态栏提示；
// themeErr 非空表示主题加载失败，已回退默认主题。
// 界面只消费配置中的显示相关字段（主题、歌词行数、区块间距）。
func New(client *ipc.Client, st ipc.State, cfg config.Config, dirs config.Dirs, theme Theme, themeName string, cfgErr, themeErr error) Model {
	if themeName == "" {
		themeName = defaultThemeName
	}
	m := Model{
		srv:              client,
		graphics:         newGraphicsModel(),
		dirs:             dirs,
		lyricLines:       cfg.EffectiveLyricLines(),
		lyricGapAbove:    cfg.EffectiveLyricGapAbove(),
		lyricGapBelow:    cfg.EffectiveLyricGapBelow(),
		playbackGapBelow: cfg.EffectivePlaybackGapBelow(),
		volumeStep:       cfg.EffectiveVolumeStep(),
		seekStep:         cfg.EffectiveSeekStep(),
		theme:            theme,
		themeName:        themeName,
		sty:              newStyles(theme),
		keys:             defaultKeyMap(),
		stack:            []screen{checkingScreen{}},
	}
	if cfgErr != nil {
		m.errNote = "配置文件有误，已按默认配置运行：" + cfgErr.Error()
	}
	if themeErr != nil {
		if m.errNote != "" {
			m.errNote += "；"
		}
		m.errNote += "主题加载失败，已使用默认主题：" + themeErr.Error()
	}
	m.initCmd = m.applyState(st)
	return m
}

// ServerGone 报告与后端的连接是否已断开（供 main 在退出后提示）。
func (m Model) ServerGone() bool { return m.serverGone }

func (m Model) Init() tea.Cmd {
	return tea.Batch(listenServerCmd(m.srv), m.initCmd, m.graphics.init())
}

// Update 是 Bubble Tea 入口：处理一次消息后对齐封面与终端图片。两者都是幂等的对账，
// 没有变化就不做事；放在这里而不是各处理分支里，页面切换、状态推送、窗口变化、
// 刷新就都自动覆盖，不会漏掉某个入口。
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.handle(msg)
	return m, tea.Batch(cmd, m.syncCover(), m.syncGraphics())
}

// handle 是 Update 之外的统一入口：原地修改 Model，只返回需要执行的 Cmd。
// 共享的播放状态、定时器与弹窗在此处理；其余消息交给当前页面与图片协商。
func (m *Model) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if p := m.openPopup(); p != nil {
			p.resize(m)
		}
		return m.broadcast(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case serverEventMsg:
		return m.handleServerEvent(ipc.Message(msg))
	case serverGoneMsg:
		// 连接中断（后端可能在自动重启）：尝试重连，超时后退出。
		m.reconnecting = true
		m.errNote = "与播放服务的连接中断，正在重连…"
		return m.reconnectCmd()
	case reconnectedMsg:
		m.reconnecting = false
		m.errNote = ""
		m.srv = msg.client
		cmd := m.applyState(msg.st)
		return tea.Batch(cmd, listenServerCmd(m.srv), m.globalRefresh())
	case reconnectFailedMsg:
		m.reconnecting = false
		m.serverGone = true
		return m.quitGraphics()
	case lyricsMsg:
		return m.applyLyrics(msg)
	case coverLoadedMsg:
		if msg.url == m.cover.url && msg.seq == m.cover.seq {
			m.cover.image, m.cover.loading, m.cover.failed = msg.image, false, msg.err != nil
			m.cover.errorText = ""
			if msg.err != nil {
				m.cover.errorText = msg.err.Error()
			}
			m.cover.art = ""
			m.refreshCoverArt()
		}
	case lyricTickMsg:
		if msg.seq != m.lyricSeq {
			return nil // 过期定时器（暂停/切歌后残留）
		}
		m.lyricTicking = false
		return m.scheduleLyricTick()
	case playTickMsg:
		if msg.seq != m.playSeq {
			return nil // 过期定时器（暂停/切歌后残留）
		}
		m.playTicking = false
		m.beat++
		return m.schedulePlayTick()
	case noteExpiredMsg:
		if msg.id == m.noteID {
			m.note = ""
			m.noteIsErr = false
		}
	case revealTickMsg:
		if msg.seq != m.revealSeq {
			return nil // 过期定时器（切歌后残留）
		}
		m.revealTicking = false
		m.revealN++
		return m.scheduleRevealTick()
	}
	// 其余消息要么属于栈里的某个页面（拉取结果、定时器），要么属于图片协商，各看各的。
	return tea.Batch(m.broadcast(msg), m.handleGraphics(msg))
}

// handleServerEvent 处理后端推送的事件，并重新挂起事件监听。
func (m *Model) handleServerEvent(msg ipc.Message) tea.Cmd {
	listen := listenServerCmd(m.srv)
	var cmd tea.Cmd
	switch msg.Type {
	case ipc.TState:
		var st ipc.State
		if msg.DecodeData(&st) == nil {
			cmd = m.applyState(st)
		}
	case ipc.TNote:
		var n ipc.Note
		if msg.DecodeData(&n) == nil {
			cmd = m.setNote(n.Text, n.Err)
		}
	case ipc.TLyrics:
		var lm ipc.LyricsMsg
		if msg.DecodeData(&lm) == nil {
			cmd = m.applyLyrics(lm)
		}
	case ipc.TPlaylistChanged:
		var pc ipc.PlaylistChangedMsg
		if msg.DecodeData(&pc) == nil {
			cmd = m.broadcast(playlistChangedMsg{playlistID: pc.PlaylistID})
		}
	}
	return tea.Batch(cmd, listen)
}

// applyState 应用后端推送的状态快照：入口页面流转、切歌重置与定时器调度，
// 最后通知当前页面并刷新封面与弹窗。
func (m *Model) applyState(st ipc.State) tea.Cmd {
	prev := m.st
	m.st = st
	m.stAt = time.Now()

	var cmds []tea.Cmd

	// 入口页面流转：收到首份快照即进歌单页，不等登录态确认——本地歌单不依赖网络，
	// 在线部分随后端的确认结果补充。有待播曲目时直接进它所在的歌单（歌单身份随队列
	// 快照恢复，不靠歌曲反查）。登录态结论后来变化（确认完成、登录成功或失效）时歌单页
	// 重拉，在线部分随之增减；登录页在登录成功后自动返回（见 loginScreen.stateApplied）。
	if m.atEntry() {
		m.show(&playlistsScreen{})
		cmds = append(cmds, m.current().reload(m))
		if st.Playing != nil && st.Queue.Playlist.ID != 0 {
			next, cmd := newSongsScreen(m, st.Queue.Playlist)
			m.push(next)
			cmds = append(cmds, cmd)
		}
	} else if connectionSettled(prev, st) {
		// 栈里每一页都重拉：离线时失败的在线部分在网络恢复后自动补上，登录后在线歌单
		// 自动出现，不论相关页面是否在最上层。网络恢复时「正在确认网络」的提示随之撤下。
		if prev.Offline && !st.Offline {
			m.note, m.noteIsErr = "", false
			m.cover.failed = false // 网络恢复：失败的封面随下一次对账自动重拉
		}
		for _, s := range m.stack {
			cmds = append(cmds, s.reload(m))
		}
	}

	// 记住最近一次后端报告的实际等级：切歌拉取播放地址期间新曲目的等级未知
	// （后端不伪造），头部据此沿用旧值而不是回退到偏好（见 headerRight）。
	if st.Playing != nil && st.Playing.Level != "" {
		m.lastLevel = st.Playing.Level
	}

	// 播放状态变化：切歌时重置歌词与定时器，按意图安排曲名逐字出现。
	trackChanged := playingID(prev.Playing) != playingID(st.Playing)
	if trackChanged {
		m.errNote, m.note, m.noteIsErr = "", "", false
		// 切歌后重置歌词，残留滚动定时器由序号作废；新歌词由后端推送。
		m.lyrics, m.lyricSongID, m.lyricCur = nil, 0, -1
		m.lyricTicking, m.playTicking, m.revealTicking = false, false, false
		m.lyricSeq, m.playSeq, m.revealSeq = m.lyricSeq+1, m.playSeq+1, m.revealSeq+1
		if st.Playing != nil {
			m.revealTarget = []rune(st.Playing.Song.Name + " - " + st.Playing.Song.Artists)
			// 待播/歌曲间隔中直接完整显示；开播时（含间隔到期）再逐字出现。
			if st.Paused || st.GapLeft > 0 {
				m.revealN = len(m.revealTarget)
			} else {
				m.revealN = 0
				cmds = append(cmds, m.scheduleRevealTick())
			}
		} else {
			m.revealTarget, m.revealN = nil, 0
		}
	} else if prev.GapLeft > 0 && st.GapLeft == 0 && st.Playing != nil && !st.Paused {
		// 歌曲间隔到期开播：曲名逐字出现。
		m.revealN, m.revealTicking = 0, false
		m.revealSeq++
		cmds = append(cmds, m.scheduleRevealTick())
	}
	if trackChanged || prev.Paused != st.Paused || prev.Loading != st.Loading {
		cmds = append(cmds, m.schedulePlayTick())
	}
	cmds = append(cmds, m.resetLyricTick(), m.current().stateApplied(m, prev, st))

	// 队列弹窗随状态重建行；播放停止时自行关闭。其余弹窗不随状态变化。
	if p, ok := m.openPopup().(stateAware); ok {
		p.stateApplied(m, st)
	}
	return tea.Batch(cmds...)
}

// handleKey 处理按键：退出键在任何状态都生效；弹窗打开时 esc/b 关闭、弹窗自己的键
// 优先，其余键照常落到全局键；然后是任何页面都生效的全局键与入口页面之外的播放键；
// 页面键只在没有弹窗时交给当前页面（弹窗盖在页面上，页面的点歌等操作不应被误触）。
func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := m.quitKey(msg); ok {
		return cmd
	}
	if p := m.openPopup(); p != nil {
		if key.Matches(msg, m.keys.Back) {
			m.closePopups()
			return nil
		}
		if cmd, handled := p.handleKey(m, msg); handled {
			return cmd
		}
	}
	// 全局键在任何页面生效；弹窗打开时也一样（其他弹窗的触发键会切换到对应弹窗）。
	if key.Matches(msg, m.keys.Help) {
		m.togglePopup(&m.helpPopup)
		return nil
	}
	// 全局刷新（自救）：任何页面可用，强制前后端重新对齐所有状态，不影响当前播放与队列。
	if key.Matches(msg, m.keys.Refresh) {
		return m.globalRefresh()
	}
	// 登录页按需进入：二维码会话只在登录页开着期间存在，不在任何时刻自动弹出。
	if key.Matches(msg, m.keys.Login) && !m.onLogin() {
		_ = m.srv.Send(ipc.TLoginStart, nil)
		m.push(&loginScreen{})
		return nil
	}
	if key.Matches(msg, m.keys.Quality) {
		if !m.st.QualitySelection {
			return m.setNote("后端版本较旧，请按 q 完全退出并重新打开 Molpe", true)
		}
		m.togglePopup(&m.qualityPicker)
		return nil
	}
	if key.Matches(msg, m.keys.Toggle) && m.st.Playing != nil {
		_ = m.srv.Send(ipc.TToggle, nil)
		return nil
	}
	// 播放控制在入口页面不可用：此时还没有收到后端快照。
	if !m.atEntry() {
		switch {
		case key.Matches(msg, m.keys.Queue):
			if m.st.Playing == nil {
				return m.setNote("当前没有正在播放的曲目", false)
			}
			m.togglePopup(&m.queuePopup)
			return nil
		case key.Matches(msg, m.keys.Next):
			_ = m.srv.Send(ipc.TNext, nil)
			return nil
		case key.Matches(msg, m.keys.Prev):
			_ = m.srv.Send(ipc.TPrev, nil)
			return nil
		case key.Matches(msg, m.keys.ModeCycle):
			_ = m.srv.Send(ipc.TCycleMode, nil)
			return nil
		case key.Matches(msg, m.keys.Theme):
			m.togglePopup(&m.themePicker)
			return nil
		case key.Matches(msg, m.keys.VolumeUp):
			_ = m.srv.Send(ipc.TVolumeDelta, ipc.VolumeCmd{Delta: m.volumeStep})
			return nil
		case key.Matches(msg, m.keys.VolumeDown):
			_ = m.srv.Send(ipc.TVolumeDelta, ipc.VolumeCmd{Delta: -m.volumeStep})
			return nil
		case key.Matches(msg, m.keys.SeekBack):
			_ = m.srv.Send(ipc.TSeek, ipc.SeekCmd{OffsetMs: -int64(m.seekStep) * 1000})
			return nil
		case key.Matches(msg, m.keys.SeekFwd):
			_ = m.srv.Send(ipc.TSeek, ipc.SeekCmd{OffsetMs: int64(m.seekStep) * 1000})
			return nil
		}
	}
	if m.openPopup() != nil {
		return nil
	}
	return m.current().update(m, msg)
}

// quitKey 处理退出类按键：q 完全退出（通知后端停止播放并结束），
// Q 转入后台（仅关闭界面，后端继续播放）。ok 表示按键已被消费。
func (m *Model) quitKey(msg tea.KeyPressMsg) (cmd tea.Cmd, ok bool) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		_ = m.srv.Send(ipc.TShutdown, nil)
		return m.quitGraphics(), true
	case key.Matches(msg, m.keys.Detach):
		return m.quitGraphics(), true
	}
	return nil, false
}

// noteTTL 状态栏普通提示的展示时长，到期后恢复显示播放信息。
const noteTTL = 3 * time.Second

// noteExpiredMsg 提示到期消息；id 与当前提示序号一致时才清除。
type noteExpiredMsg struct{ id int }

// setNote 设置状态栏一次性提示并安排到期自动清除；isErr 为 true 时按错误样式展示。
// 常驻状态（如等待网络重试）不走提示，由快照字段驱动状态栏显示，恢复后自动消失。
func (m *Model) setNote(s string, isErr bool) tea.Cmd {
	m.note = s
	m.noteIsErr = isErr
	m.noteID++
	id := m.noteID
	return tea.Tick(noteTTL, func(time.Time) tea.Msg { return noteExpiredMsg{id} })
}

// bodyHeight 正文区高度：底部播放信息块（音符舞台 + 歌名行 + 进度线）/帮助行与各间距锚定在屏幕底部；
// 封面内嵌的页面歌词画在正文内，外层歌词区与其上间距不占位。
func (m Model) bodyHeight(embedsCover bool) int {
	h := m.height - chromeFixed - m.lyricGapBelow - m.playbackGapBelow
	if !embedsCover {
		h -= m.lyricLines + m.lyricGapAbove
	}
	return max(1, h)
}

// listHeight 普通页面列表的可见行数。
func (m Model) listHeight() int {
	return m.bodyHeight(false)
}

// globalRefresh 全局刷新（r 键或重连后）：后端重新对齐播放/登录/歌词状态并推送
// 全量快照，封面失败状态清零，栈里每一级页面重拉自己的数据。幂等，连按无害。
// 离线时 r 只是探测：页面不立即重拉（反正会失败），网络恢复、快照标记翻转时再重拉；
// 探测期间先给一条提示，让按键有回应。
func (m *Model) globalRefresh() tea.Cmd {
	_ = m.srv.Send(ipc.TRefresh, nil)
	m.cover.failed = false
	if m.st.Offline {
		return m.setNote("正在确认网络…", false)
	}
	var cmds []tea.Cmd
	for _, s := range m.stack {
		cmds = append(cmds, s.reload(m))
	}
	return tea.Batch(cmds...)
}

func (m Model) View() tea.View {
	v := tea.NewView(renderRoot(m.buildViewState(), m.sty))
	v.AltScreen = true
	v.BackgroundColor = m.theme.BackgroundColor()
	v.WindowTitle = "木末 Molpe"
	return v
}

// buildViewState 将 Model 收敛为一帧界面的纯数据快照，供渲染层消费。
// 列表项等已有切片直接引用，不做拷贝；歌词文本逐条复制以隔离内部类型。
func (m *Model) buildViewState() viewState {
	cur := m.current()
	s := viewState{
		width:            m.width,
		height:           m.height,
		headerRight:      m.headerRight(),
		embedsCover:      cur.embedsCover(),
		lyricCur:         m.lyricCur,
		lyricLines:       m.lyricLines,
		gapAbove:         m.lyricGapAbove,
		gapBelow:         m.lyricGapBelow,
		playbackGapBelow: m.playbackGapBelow,
		helpBindings:     m.keys.helpLine(),
		body:             cur.body(m),
	}
	s.progress = progressView{pos: m.playPos(), ok: m.st.Playing != nil}
	if m.st.Playing != nil {
		s.progress.dur = m.st.Playing.Song.Duration.Seconds()
	}
	if len(m.lyrics) > 0 {
		s.lyrics = make([]string, len(m.lyrics))
		for i, l := range m.lyrics {
			s.lyrics[i] = l.Text
		}
	}
	s.status = m.statusState()

	if p := m.openPopup(); p != nil {
		s.popup = p.snapshot(m)
	}
	return s
}

// headerRight 构建头部右侧的次要信息：模式 · 音质 · 音量。
// 音质显示当前曲目的实际等级；切歌取址期间等级未知，沿用最近一次的实际等级
// （否则无损切无损会闪一次偏好的 Hi-Res）；没有当前曲目时显示配置的偏好音质。
func (m Model) headerRight() string {
	q := m.st.Quality
	if p := m.st.Playing; p != nil {
		if p.Level != "" {
			q = p.Level
		} else if m.lastLevel != "" {
			q = m.lastLevel
		}
	}
	return strings.Join([]string{
		modeLabel(m.st.Queue.Mode),
		qualityLabel(q),
		fmt.Sprintf("%d%%", m.st.Volume),
	}, " · ")
}

func (m Model) statusState() statusView {
	st := statusView{err: m.errNote, note: m.note}
	if m.st.Playing == nil {
		return st
	}
	st.playing = true
	st.paused = m.st.Paused
	st.frame = m.beat
	st.elapsed = m.playPos()
	st.duration = m.st.Playing.Song.Duration.Seconds()
	track := m.st.Playing.Song.Name + " - " + m.st.Playing.Song.Artists
	// 逐字出现中：只展示已出现的部分，末尾加光标块。
	if len(m.revealTarget) > 0 && m.revealN < len(m.revealTarget) {
		track = string(m.revealTarget[:m.revealN]) + "▌"
	}
	st.track = track
	if pos, total, ok := m.queuePosition(); ok {
		st.pos, st.total = pos, total
	}
	st.nextUp = len(m.st.Queue.NextUp)
	st.netRetry = m.st.NetRetry
	st.loading = m.st.Loading
	st.noteErr = m.noteIsErr
	return st
}

// queuePosition 返回当前曲在歌单中的位置（从 1 计）与歌单总数。
func (m Model) queuePosition() (pos, total int, ok bool) {
	if m.st.Playing == nil {
		return 0, len(m.st.Queue.Songs), false
	}
	for i, s := range m.st.Queue.Songs {
		if s.ID == m.st.Playing.Song.ID {
			return i + 1, len(m.st.Queue.Songs), true
		}
	}
	return 0, len(m.st.Queue.Songs), false
}

func modeLabel(mode queue.Mode) string {
	switch mode {
	case queue.ModeSequential:
		return "顺序"
	case queue.ModeLoop:
		return "循环"
	case queue.ModeRandom:
		return "随机"
	}
	return "未知"
}

// playingID 返回快照中在播曲目的 ID；没有在播曲目为 -1。
func playingID(p *ipc.Playing) int64 {
	if p == nil {
		return -1
	}
	return p.Song.ID
}
