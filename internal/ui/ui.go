// Package ui 提供基于 Bubble Tea 的终端界面。
//
// 界面是播放守护进程（molpe daemon）的纯客户端：不直接持有网易云接口、
// 播放器、队列与 MPRIS 资源，一切播放状态来自后端推送的 ipc.State 快照，
// 一切操作通过 IPC 命令发给后端。播放位置等连续变化的量由快照中的位置
// 锚点本地外推，不向后端周期轮询。
package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"molpe/internal/config"
	"molpe/internal/ipc"
	"molpe/internal/netease"
	"molpe/internal/queue"
)

type page int

const (
	pageChecking  page = iota // 等待后端确认登录态
	pageLogin                 // 二维码登录
	pagePlaylists             // 一级菜单：歌单列表
	pageSongs                 // 二级菜单：歌单内歌曲（左封面/歌词，右歌曲列表）
)

type keyMap struct {
	Up         key.Binding
	Down       key.Binding
	Top        key.Binding
	Bottom     key.Binding
	Enter      key.Binding
	Back       key.Binding
	Toggle     key.Binding
	SeekBack   key.Binding
	SeekFwd    key.Binding
	Next       key.Binding
	Prev       key.Binding
	PlayNext   key.Binding
	ModeCycle  key.Binding
	VolumeUp   key.Binding
	VolumeDown key.Binding
	Refresh    key.Binding // 全局刷新：前后端状态强制对齐（自救入口）
	Queue      key.Binding // 播放队列弹窗
	Delete     key.Binding // 弹窗内删除选中曲目
	Theme      key.Binding // 主题选择弹窗
	Quality    key.Binding // 音质选择弹窗
	Detach     key.Binding // 转入后台：关闭界面，后端继续播放
	Quit       key.Binding
}

// defaultKeyMap 返回默认按键绑定；后续将支持在配置文件中覆盖。
func defaultKeyMap() keyMap {
	return keyMap{
		Up:         key.NewBinding(key.WithKeys("k", "up"), key.WithHelp("k/↑", "上")),
		Down:       key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("j/↓", "下")),
		Top:        key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "顶部")),
		Bottom:     key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "底部")),
		Enter:      key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "进入")),
		Back:       key.NewBinding(key.WithKeys("b", "esc"), key.WithHelp("b/esc", "返回")),
		Toggle:     key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "播放/暂停")),
		SeekBack:   key.NewBinding(key.WithKeys("left"), key.WithHelp("←/→", "快退/快进")),
		SeekFwd:    key.NewBinding(key.WithKeys("right"), key.WithHelp("", "")),
		Next:       key.NewBinding(key.WithKeys("]"), key.WithHelp("]", "下一首")),
		Prev:       key.NewBinding(key.WithKeys("["), key.WithHelp("[", "上一首")),
		PlayNext:   key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "下一首播放")),
		ModeCycle:  key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "播放模式")),
		VolumeUp:   key.NewBinding(key.WithKeys("+", "="), key.WithHelp("+/-", "音量")),
		VolumeDown: key.NewBinding(key.WithKeys("-"), key.WithHelp("", "")),
		Refresh:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "刷新")),
		Queue:      key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "队列")),
		Delete:     key.NewBinding(key.WithKeys("delete", "ctrl+d"), key.WithHelp("del", "删除")),
		Theme:      key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "主题")),
		Quality:    key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "音质")),
		Detach:     key.NewBinding(key.WithKeys("Q"), key.WithHelp("Q", "后台")),
		Quit:       key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "退出")),
	}
}

// Model 是 TUI 的根模型。
type Model struct {
	srv  *ipc.Client
	dirs config.Dirs

	theme     Theme
	themeName string // 当前主题名（对应 themes/<name>.json）
	sty       styles
	keys      keyMap

	page      page
	login     loginModel
	playlists playlistsPage
	songs     songsPage
	popup     queuePopup    // 播放队列弹窗
	picker    themePicker   // 主题选择弹窗
	quality   qualityPicker // 音质选择弹窗
	cover     coverModel
	graphics  graphicsModel

	st        ipc.State // 最新服务端状态快照
	stAt      time.Time // 快照接收时刻（播放位置本地外推的基准）
	lastLevel string    // 最近一次后端报告的实际音质等级；切歌取址期间沿用，避免头部闪动

	lyrics      []netease.LyricLine // 当前曲目歌词（按时间排序）
	lyricSongID int64               // 歌词所属歌曲 ID
	lyricCur    int                 // 当前歌词行下标，-1 表示尚未到第一句

	lyricLines       int // 歌词显示总行数（配置 lyric_lines）
	lyricGapAbove    int // 歌词区与正文区之间的空行数（配置 lyric_gap_above）
	lyricGapBelow    int // 歌词区与进度条之间的空行数（配置 lyric_gap_below）
	playbackGapBelow int // 播放信息块与操作帮助行之间的空行数（配置 playback_gap_below）
	volumeStep       int // 音量调节步进百分比（配置 volume_step）
	seekStep         int // 快退/快步进秒数（配置 seek_step）

	lyricTicking    bool // 歌词滚动定时器是否在运行
	lyricSeq        int  // 定时器序号，用于丢弃暂停/切歌后残留的过期定时器
	progressTicking bool // 进度条定时器是否在运行
	progressSeq     int  // 定时器序号，用于丢弃暂停/切歌后残留的过期定时器
	loginTicking    bool // 登录页状态行帧动画定时器是否在运行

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

// ShortHelp 返回当前页面的按键提示（供底部帮助行渲染）。
func (m Model) ShortHelp() []key.Binding {
	switch m.page {
	case pageLogin:
		return []key.Binding{m.keys.Quality, m.keys.Refresh, m.keys.Detach, m.keys.Quit}
	case pagePlaylists:
		return []key.Binding{m.keys.Up, m.keys.Down, m.keys.Enter, m.keys.Quality, m.keys.SeekBack, m.keys.Next, m.keys.Prev,
			m.keys.ModeCycle, m.keys.Queue, m.keys.Theme, m.keys.VolumeUp, m.keys.Refresh, m.keys.Detach, m.keys.Quit}
	case pageSongs:
		enter := m.keys.Enter
		enter.SetHelp("enter", "播放")
		return []key.Binding{m.keys.Up, m.keys.Down, enter, m.keys.Toggle, m.keys.Quality, m.keys.SeekBack, m.keys.PlayNext,
			m.keys.Next, m.keys.Prev, m.keys.ModeCycle, m.keys.Queue, m.keys.Theme, m.keys.VolumeUp, m.keys.Back, m.keys.Detach, m.keys.Quit}
	default:
		return []key.Binding{m.keys.Detach, m.keys.Quit}
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(listenServerCmd(m.srv), m.initCmd, m.graphics.init())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	model := next.(Model)
	graphicsCmd := model.syncGraphics()
	return model, tea.Batch(cmd, graphicsCmd)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.playlists.list.SetHeight(m.listHeight())
		m.songs.list.SetHeight(songsLayout(m.width, m.songsBodyHeight(), m.lyricLines).listHeight)
		if m.popup.open {
			m.popup.height = max(5, min(queuePopupMaxRows, m.height-6))
			m.popup.ensureVisible()
		}
		if m.picker.open {
			m.picker.list.SetHeight(themePickerHeight(m.height))
		}
		if m.quality.open {
			m.quality.list.SetHeight(qualityPickerHeight(m.height))
		}
		return m, m.syncCover()
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case serverEventMsg:
		return m.handleServerEvent(ipc.Message(msg))
	case serverGoneMsg:
		// 连接中断（后端可能在自动重启）：尝试重连，超时后退出。
		m.reconnecting = true
		m.errNote = "与播放服务的连接中断，正在重连…"
		return m, m.reconnectCmd()
	case reconnectedMsg:
		m.reconnecting = false
		m.errNote = ""
		m.srv = msg.client
		cmd := m.applyState(msg.st)
		return m, tea.Batch(cmd, listenServerCmd(m.srv), m.globalRefresh())
	case reconnectFailedMsg:
		m.reconnecting = false
		m.serverGone = true
		cmd := m.quitGraphics()
		return m, cmd
	case playlistsFetchedMsg:
		m.playlists.loading = false
		m.playlists.err = msg.err
		if msg.err == nil {
			m.playlists.list.SetItems(msg.playlists)
			return m, nil
		}
		// 拉取失败：自动重试直到成功（重试本身即网络探测）。
		return m, m.schedulePlaylistsRetry()
	case playlistsRetryMsg:
		// 已成功、正在拉取或已有新失败（新定时器已安排）时不重复发起。
		if m.playlists.err == nil || m.playlists.loading {
			return m, nil
		}
		m.playlists.loading = true
		return m, fetchPlaylistsCmd(m.srv)
	case songsFetchedMsg:
		// 过期响应（快速切换歌单时先发出的慢请求）直接丢弃。
		if msg.playlistID != m.songs.playlist.ID {
			return m, nil
		}
		m.songs.loading = false
		m.songs.err = msg.err
		if msg.err == nil {
			m.songs.list.SetItems(msg.songs)
			m.followCurrent()
			return m, nil
		}
		return m, m.scheduleSongsRetry(msg.playlistID)
	case songsRetryMsg:
		// 离开歌曲页后不再后台重试（重新进入歌单会触发全新拉取）。
		if m.page != pageSongs || msg.playlistID != m.songs.playlist.ID || m.songs.err == nil || m.songs.loading {
			return m, nil
		}
		m.songs.loading = true
		return m, fetchSongsCmd(m.srv, msg.playlistID)
	case lyricsMsg:
		return m.handleLyrics(msg)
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
		return m, nil
	case lyricTickMsg:
		if msg.seq != m.lyricSeq {
			return m, nil // 过期定时器（暂停/切歌后残留）
		}
		m.lyricTicking = false
		return m, m.scheduleLyricTick()
	case progressTickMsg:
		if msg.seq != m.progressSeq {
			return m, nil // 过期定时器（暂停/切歌后残留）
		}
		m.progressTicking = false
		return m, m.scheduleProgressTick()
	case noteExpiredMsg:
		if msg.id == m.noteID {
			m.note = ""
			m.noteIsErr = false
		}
		return m, nil
	case revealTickMsg:
		if msg.seq != m.revealSeq {
			return m, nil // 过期定时器（切歌后残留）
		}
		m.revealTicking = false
		m.revealN++
		return m, m.scheduleRevealTick()
	case qrArtMsg:
		if msg.url == m.login.renderedURL {
			m.login.art = msg.art
			if msg.err != nil {
				m.login.status = "渲染二维码失败：" + msg.err.Error()
			}
		}
		return m, m.scheduleLoginTick()
	case loginTickMsg:
		m.loginTicking = false
		if m.page != pageLogin {
			return m, nil
		}
		m.login.frame++
		return m, m.scheduleLoginTick()
	}
	return m.handleGraphics(msg)
}

// handleServerEvent 处理后端推送的事件，并重新挂起事件监听。
func (m Model) handleServerEvent(msg ipc.Message) (tea.Model, tea.Cmd) {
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
	}
	return m, tea.Batch(cmd, listen)
}

// applyState 应用后端推送的状态快照：页面流转、切歌重置、定时器调度。
func (m *Model) applyState(st ipc.State) tea.Cmd {
	prev := m.st
	m.st = st
	m.stAt = time.Now()

	var cmds []tea.Cmd

	// 页面流转：登录态确认后按账号状态进入对应页面。
	if st.Checked {
		switch {
		case st.Account != nil && (m.page == pageChecking || m.page == pageLogin):
			m.page = pagePlaylists
			cmds = append(cmds, m.fetchPlaylists())
		case st.Account == nil && m.page == pageChecking:
			// 二维码会话由后端在确认未登录后自动创建（含过期重建）。
			m.page = pageLogin
		}
	}

	// 二维码会话变化：更新状态文案并按需重新渲染字符画。
	if qrChanged(prev.QR, st.QR) {
		cmds = append(cmds, m.updateQR(st.QR))
	}

	// 记住最近一次后端报告的实际等级：切歌拉取播放地址期间新曲目的等级未知
	// （后端不伪造），头部据此沿用旧值而不是回退到偏好（见 headerRight）。
	if st.Playing != nil && st.Playing.Level != "" {
		m.lastLevel = st.Playing.Level
	}

	// 播放状态变化。
	prevID, curID := int64(-1), int64(-1)
	if prev.Playing != nil {
		prevID = prev.Playing.Song.ID
	}
	if st.Playing != nil {
		curID = st.Playing.Song.ID
	}
	trackChanged := curID != prevID
	if trackChanged {
		// 光标跟到新曲上（它在本歌单里时）。
		m.followCurrent()
		m.errNote = ""
		m.note = ""
		m.noteIsErr = false
		// 切歌后重置歌词，残留滚动定时器由序号作废；新歌词由后端推送。
		m.lyrics = nil
		m.lyricSongID = 0
		m.lyricCur = -1
		m.lyricTicking = false
		m.lyricSeq++
		m.progressTicking = false
		m.progressSeq++
		m.revealTicking = false
		m.revealSeq++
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
			m.revealTarget = nil
			m.revealN = 0
		}
	} else if prev.GapLeft > 0 && st.GapLeft == 0 && st.Playing != nil && !st.Paused {
		// 歌曲间隔到期开播：曲名逐字出现。
		m.revealN = 0
		m.revealTicking = false
		m.revealSeq++
		cmds = append(cmds, m.scheduleRevealTick())
	}
	if trackChanged || prev.Paused != st.Paused || prev.Loading != st.Loading {
		cmds = append(cmds, m.scheduleProgressTick())
	}
	cmds = append(cmds, m.resetLyricTick())

	// 队列弹窗随状态刷新；播放停止时关闭。
	if m.popup.open {
		if st.Playing == nil {
			m.popup.open = false
		} else {
			m.buildQueueRows()
			m.popup.normalizeCursor(1)
			m.popup.ensureVisible()
		}
	}
	cmds = append(cmds, m.syncCover())
	return tea.Batch(cmds...)
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.quality.open {
		return m.updateQualityPicker(msg)
	}
	// 弹窗打开时按键全部由弹窗处理（主题选择弹窗优先）。
	if m.picker.open {
		return m.updatePicker(msg)
	}
	if m.popup.open {
		return m.updatePopup(msg)
	}

	if nm, cmd, ok := m.quitKey(msg); ok {
		return nm, cmd
	}

	// 全局刷新（自救）：任何页面可用，强制前后端重新对齐所有状态，
	// 不影响当前播放与队列。
	if key.Matches(msg, m.keys.Refresh) {
		return m, m.globalRefresh()
	}
	if key.Matches(msg, m.keys.Quality) {
		if !m.st.QualitySelection {
			return m, m.setNote("后端版本较旧，请按 q 完全退出并重新打开 Molpe", true)
		}
		m.openQualityPicker()
		return m, nil
	}

	if key.Matches(msg, m.keys.Toggle) && m.st.Playing != nil {
		_ = m.srv.Send(ipc.TToggle, nil)
		return m, nil
	}

	// 队列与音量控制在非登录页全局可用。
	if m.page != pageLogin {
		switch {
		case key.Matches(msg, m.keys.Queue):
			if m.st.Playing == nil {
				return m, m.setNote("当前没有正在播放的曲目", false)
			}
			m.openQueuePopup()
			return m, nil
		case key.Matches(msg, m.keys.Next):
			_ = m.srv.Send(ipc.TNext, nil)
			return m, nil
		case key.Matches(msg, m.keys.Prev):
			_ = m.srv.Send(ipc.TPrev, nil)
			return m, nil
		case key.Matches(msg, m.keys.ModeCycle):
			_ = m.srv.Send(ipc.TCycleMode, nil)
			return m, nil
		case key.Matches(msg, m.keys.Theme):
			m.openThemePicker()
			return m, nil
		case key.Matches(msg, m.keys.VolumeUp):
			_ = m.srv.Send(ipc.TVolumeDelta, ipc.VolumeCmd{Delta: m.volumeStep})
			return m, nil
		case key.Matches(msg, m.keys.VolumeDown):
			_ = m.srv.Send(ipc.TVolumeDelta, ipc.VolumeCmd{Delta: -m.volumeStep})
			return m, nil
		case key.Matches(msg, m.keys.SeekBack):
			_ = m.srv.Send(ipc.TSeek, ipc.SeekCmd{OffsetMs: -int64(m.seekStep) * 1000})
			return m, nil
		case key.Matches(msg, m.keys.SeekFwd):
			_ = m.srv.Send(ipc.TSeek, ipc.SeekCmd{OffsetMs: int64(m.seekStep) * 1000})
			return m, nil
		}
	}

	switch m.page {
	case pagePlaylists:
		switch {
		case key.Matches(msg, m.keys.Up):
			m.playlists.list.Move(-1)
		case key.Matches(msg, m.keys.Down):
			m.playlists.list.Move(1)
		case key.Matches(msg, m.keys.Top):
			m.playlists.list.GoTop()
		case key.Matches(msg, m.keys.Bottom):
			m.playlists.list.GoBottom()
		case key.Matches(msg, m.keys.Enter):
			p, ok := m.playlists.list.Selected()
			if !ok {
				return m, nil
			}
			m.songs = songsPage{playlist: p, loading: true}
			m.songs.list.SetHeight(songsLayout(m.width, m.songsBodyHeight(), m.lyricLines).listHeight)
			m.page = pageSongs
			return m, m.fetchSongs(p.ID)
		}
	case pageSongs:
		switch {
		case key.Matches(msg, m.keys.Up):
			m.songs.list.Move(-1)
		case key.Matches(msg, m.keys.Down):
			m.songs.list.Move(1)
		case key.Matches(msg, m.keys.Top):
			m.songs.list.GoTop()
		case key.Matches(msg, m.keys.Bottom):
			m.songs.list.GoBottom()
		case key.Matches(msg, m.keys.Back):
			m.page = pagePlaylists
		case key.Matches(msg, m.keys.Enter), key.Matches(msg, m.keys.PlayNext):
			song, ok := m.songs.list.Selected()
			if !ok {
				return m, nil
			}
			if key.Matches(msg, m.keys.PlayNext) {
				_ = m.srv.Send(ipc.TPlayNext, ipc.PlayNextCmd{Song: song})
			} else if err := m.srv.Send(ipc.TPlaySong, ipc.PlaySongCmd{Playlist: m.songs.list.Items(), Song: song}); err != nil {
				return m, m.setNote("播放失败："+err.Error(), true)
			}
		}
	}
	return m, nil
}

// quitKey 处理退出类按键：q 完全退出（通知后端停止播放并结束），
// Q 转入后台（仅关闭界面，后端继续播放）。ok 表示按键已被消费。
func (m Model) quitKey(msg tea.KeyPressMsg) (nm Model, cmd tea.Cmd, ok bool) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		_ = m.srv.Send(ipc.TShutdown, nil)
		cmd = m.quitGraphics()
		return m, cmd, true
	case key.Matches(msg, m.keys.Detach):
		cmd = m.quitGraphics()
		return m, cmd, true
	}
	return m, nil, false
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

// songsBodyHeight 二级菜单的正文区高度：歌词画在左栏，外层歌词区与其上间距不占位；
// 底部进度条/状态栏/帮助行与各间距锚定在屏幕底部。
func (m Model) songsBodyHeight() int {
	return max(1, m.height-chromeFixed-m.lyricGapBelow-m.playbackGapBelow)
}

// listHeight 一级菜单列表的可见行数：正文区比二级菜单多出外层歌词区与其上间距，其余相同。
func (m Model) listHeight() int {
	return max(1, m.songsBodyHeight()-m.lyricLines-m.lyricGapAbove)
}

// globalRefresh 全局刷新（r 键）：后端重新对齐播放/登录/歌词状态并推送
// 全量快照；前端重新拉取歌单列表与当前歌单歌曲。幂等，连按无害。
func (m *Model) globalRefresh() tea.Cmd {
	_ = m.srv.Send(ipc.TRefresh, nil)
	var cmds []tea.Cmd
	m.cover.failed = false
	cmds = append(cmds, m.syncCover())
	if c := m.fetchPlaylists(); c != nil {
		cmds = append(cmds, c)
	}
	if m.page == pageSongs && m.songs.playlist.ID != 0 {
		m.songs.loading = true
		cmds = append(cmds, m.fetchSongs(m.songs.playlist.ID))
	}
	return tea.Batch(cmds...)
}

// fetchPlaylists 向后端请求歌单列表。
func (m *Model) fetchPlaylists() tea.Cmd {
	if m.st.Account == nil {
		return nil
	}
	m.playlists.loading = true
	m.playlists.err = nil
	return fetchPlaylistsCmd(m.srv)
}

// fetchSongs 向后端请求歌单歌曲。
func (m *Model) fetchSongs(playlistID int64) tea.Cmd {
	return fetchSongsCmd(m.srv, playlistID)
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
func (m Model) buildViewState() viewState {
	s := viewState{
		width:            m.width,
		height:           m.height,
		headerRight:      m.headerRight(),
		lyricCur:         m.lyricCur,
		lyricLines:       m.lyricLines,
		gapAbove:         m.lyricGapAbove,
		gapBelow:         m.lyricGapBelow,
		playbackGapBelow: m.playbackGapBelow,
		helpBindings:     m.ShortHelp(),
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

	switch m.page {
	case pageChecking:
		s.body = bodyView{kind: bodyNotice, notice: "正在检查登录状态…"}
	case pageLogin:
		s.body = bodyView{kind: bodyLogin, login: loginView{
			art:    m.login.art,
			status: m.login.status,
			notice: m.login.notice,
			frame:  m.login.frame,
		}}
	case pagePlaylists:
		s.body = m.playlistsBody()
	case pageSongs:
		s.body = m.songsBody()
	}

	s.status = m.statusState()

	if m.popup.open {
		s.popup = m.popupState()
	}
	if m.picker.open {
		lv := m.picker.list.snapshot(func(_ int, name string) listItemView { return listItemView{primary: name} })
		s.picker = &lv
	}
	if m.quality.open {
		l := m.quality.list
		s.quality = &qualityPickerView{
			list: l.snapshot(func(_ int, level string) listItemView {
				it := listItemView{primary: qualityLabel(level)}
				if level == m.st.Quality {
					it.right = "当前偏好"
				}
				return it
			}),
		}
		actual := "播放后显示实际音质"
		if m.st.Loading {
			actual = "正在加载所选音质…"
		}
		details := ""
		// 实际音质以接口等级为准；解码参数仅作展示，供人工核对。
		if p := m.st.Playing; p != nil && !m.st.Loading && p.Level != "" {
			actual = "当前歌曲实际音质：" + qualityLabel(p.Level)
			if p.SampleRate > 0 {
				details = fmt.Sprintf("解码 %s · %g kHz · %s", p.Codec, float64(p.SampleRate)/1000, p.SampleFormat)
			}
		}
		s.quality = &qualityPickerView{
			list: l.snapshot(func(_ int, level string) listItemView {
				it := listItemView{primary: qualityLabel(level)}
				if level == m.st.Quality {
					it.right = "当前偏好"
				}
				return it
			}),
			actual:  actual,
			details: details,
		}
	}
	return s
}

func (m Model) playlistsBody() bodyView {
	switch {
	case m.playlists.loading:
		return bodyView{kind: bodyNotice, notice: "正在加载歌单…"}
	case m.playlists.err != nil:
		return bodyView{kind: bodyNotice, notice: m.playlists.err.Error() + "，自动重试中（按 r 立即刷新）", isErr: true}
	}
	return bodyView{kind: bodyList, list: playlistList(m.playlists.list, m.theme.Glyphs)}
}

// songsBody 将二级菜单收敛为快照：右栏为歌单内歌曲列表（在播曲目带标记），
// 左栏为在播曲目的封面、曲名与歌词。
func (m Model) songsBody() bodyView {
	switch {
	case m.songs.loading:
		return bodyView{kind: bodyNotice, notice: "正在加载歌曲…"}
	case m.songs.err != nil:
		return bodyView{kind: bodyNotice, notice: m.songs.err.Error() + "，自动重试中（按 r 立即刷新）", isErr: true}
	}
	v := songsView{
		title:      m.songs.playlist.Name,
		titleNote:  fmt.Sprintf("%d 首", m.songs.playlist.TrackCount),
		list:       songList(m.songs.list, m.st.Playing, m.theme.Glyphs),
		nowPlaying: nowPlayingView{coverStatus: "未在播放"},
	}
	if p := m.st.Playing; p != nil {
		np := &v.nowPlaying
		np.title, np.artist, np.album = p.Song.Name, p.Song.Artists, p.Song.Album
		np.coverStatus = "暂无专辑封面"
		if m.cover.loading {
			np.coverStatus = "正在加载封面…"
		} else if m.cover.failed {
			np.coverStatus = "封面加载失败\n" + m.cover.errorText + "\n按 r 重试"
		}
		np.art = m.cover.art
		if m.graphics.ready {
			np.art = renderGraphicsPlaceholder(m.graphics.id, m.graphics.width, m.graphics.height)
		} else if m.graphics.allowed && !m.graphics.failed && m.graphics.profile == colorprofile.TrueColor {
			np.art = ""
			if m.cover.image != nil {
				np.coverStatus = "正在显示封面…"
			}
		}
	}
	return bodyView{kind: bodySongs, songs: v}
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

// popupState 将队列弹窗行拍平为纯数据快照。
func (m Model) popupState() *popupView {
	pv := &popupView{cursor: m.popup.cursor, offset: m.popup.offset, height: m.popup.height}
	for _, r := range m.popup.rows {
		if r.kind == rowHeader {
			pv.rows = append(pv.rows, popupRowView{header: true, title: r.title})
			continue
		}
		pv.rows = append(pv.rows, popupRowView{
			text:    r.song.Name + " - " + r.song.Artists,
			current: r.kind == rowCurrent,
			dim:     r.kind == rowHistory || r.kind == rowUpcoming,
		})
	}
	return pv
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

// followCurrent 把二级菜单的光标移到正在播放的曲目上（它在本歌单里时）；
// 列表加载完成与切歌时调用。
func (m *Model) followCurrent() {
	if p := m.st.Playing; p != nil {
		m.songs.list.Select(func(s netease.Song) bool { return s.ID == p.Song.ID })
	}
}

// playlistList 将歌单拍平为列式列表项：序号 / 标记（创建✎ / 收藏♥）/ 歌单名 / 曲目数（右列）。
func playlistList(l listModel[netease.Playlist], g Glyphs) listView {
	return l.snapshot(func(i int, p netease.Playlist) listItemView {
		mark := g.PlaylistStarred
		if p.Created {
			mark = g.PlaylistCreated
		}
		return listItemView{
			index:   strconv.Itoa(i + 1),
			marker:  mark,
			primary: p.Name,
			right:   fmt.Sprintf("%d 首", p.TrackCount),
		}
	})
}

// songList 将歌曲拍平为列式列表项：序号 / 标记（在播▶，否则留空占位保持列宽稳定）/
// 歌名 / 艺术家 / 时长（右列）。
func songList(l listModel[netease.Song], playing *ipc.Playing, g Glyphs) listView {
	return l.snapshot(func(i int, s netease.Song) listItemView {
		it := listItemView{
			index:     strconv.Itoa(i + 1),
			marker:    " ",
			primary:   s.Name,
			secondary: s.Artists,
			right:     fmt.Sprintf("%02d:%02d", int(s.Duration.Minutes()), int(s.Duration.Seconds())%60),
		}
		if playing != nil && s.ID == playing.Song.ID {
			it.marker, it.current = strings.TrimSpace(g.Playing), true
		}
		return it
	})
}
