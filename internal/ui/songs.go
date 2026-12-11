// 二级菜单：歌单内歌曲。宽窗口左栏为在播曲目的封面、曲名与歌词，右栏为歌曲列表；
// 窄窗口歌词在上、列表在下。

package ui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// songsScreen 是二级菜单。歌词与封面由壳持有（见 nowPlaying），本页只管歌曲列表、
// 加载状态与光标：列表加载完成与切歌时光标跟到正在播放的曲目上（它在本歌单里时）。
type songsScreen struct {
	list     listModel[netease.Song]
	playlist netease.Playlist
	loading  bool  // 拉取进行中；已有列表时照常显示列表
	err      error // 最近一次拉取失败的原因
	offline  bool  // 失败是传输层的（断网或网易云不可达）
}

// songsFetchedMsg 歌曲拉取结果；playlistID 用于丢弃快速切换歌单时先发出的慢响应，
// offline 为 true 表示失败是传输层的。
type songsFetchedMsg struct {
	playlistID int64
	songs      []netease.Song
	err        error
	offline    bool
}

// newSongsScreen 进入某歌单并开始拉取歌曲；列表高度在 push 进栈时按当前窗口排好。
func newSongsScreen(m *Model, p netease.Playlist) (*songsScreen, tea.Cmd) {
	s := &songsScreen{playlist: p, loading: true}
	return s, s.load(m)
}

// load 重拉本歌单歌曲。在线歌单拉取失败不自动重试，保留已有列表并显示原因，
// 等用户按 r（唯一的探测）。
func (s *songsScreen) load(m *Model) tea.Cmd {
	s.loading = true // 上次失败的原因保留到结果到达，刷新期间提示不闪断
	return fetchSongsCmd(m.srv, s.playlist)
}

// failureText 把拉取失败的原因说给用户：传输失败统一说「网络不可用」。
func (s *songsScreen) failureText() string {
	if s.offline {
		return "网络不可用，按 r 重试"
	}
	return s.err.Error() + "，按 r 重试"
}

// resize 按当前窗口与歌词行数排出列表可见行数（宽屏为右栏高度，窄屏为歌词下方的剩余高度）。
func (s *songsScreen) resize(m *Model) {
	s.list.SetHeight(songsLayout(m.width, m.bodyHeight(true), m.lyricLines).listHeight)
}

// update 处理本页自己的消息：窗口尺寸、页面按键、拉取结果与歌单重扫通知。
func (s *songsScreen) update(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(m)
	case tea.KeyPressMsg:
		return s.handleKey(m, msg)
	case songsFetchedMsg:
		// 过期响应（快速切换歌单时先发出的慢请求）直接丢弃。
		if msg.playlistID != s.playlist.ID {
			return nil
		}
		s.loading, s.err, s.offline = false, msg.err, msg.offline
		if msg.err != nil {
			if s.playlist.Dir != "" {
				// 本地歌单读不到（目录被删或移出配置）：退回歌单页并提示，重试没有意义。
				cmd := m.pop()
				return tea.Batch(cmd, m.setNote("无法读取本地歌单「"+s.playlist.Name+"」："+msg.err.Error(), true))
			}
			return nil
		}
		s.list.SetItems(msg.songs)
		s.follow(m)
	case playlistChangedMsg:
		// 后端因本地歌曲打不开而重扫了目录：正在显示这个歌单就重拉，与队列保持一致。
		if msg.playlistID == s.playlist.ID {
			return s.load(m)
		}
	}
	return nil
}

// handleKey 处理页面专属按键（全局按键已在壳里处理）：移动光标、返回、回车播放、n 加入下一首播放。
func (s *songsScreen) handleKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, m.keys.Up):
		s.list.Move(-1)
	case key.Matches(msg, m.keys.Down):
		s.list.Move(1)
	case key.Matches(msg, m.keys.Top):
		s.list.GoTop()
	case key.Matches(msg, m.keys.Bottom):
		s.list.GoBottom()
	case key.Matches(msg, m.keys.Back):
		return m.pop()
	case key.Matches(msg, m.keys.Enter), key.Matches(msg, m.keys.PlayNext):
		song, ok := s.list.Selected()
		if !ok {
			return nil
		}
		if key.Matches(msg, m.keys.PlayNext) {
			_ = m.srv.Send(ipc.TPlayNext, ipc.PlayNextCmd{Song: song})
		} else if err := m.srv.Send(ipc.TPlaySong, ipc.PlaySongCmd{Playlist: s.playlist, Songs: s.list.Items(), Song: song}); err != nil {
			return m.setNote("播放失败："+err.Error(), true)
		}
	}
	return nil
}

// stateApplied 切歌时光标跟到新曲上。
func (s *songsScreen) stateApplied(m *Model, prev, cur ipc.State) tea.Cmd {
	if playingID(prev.Playing) != playingID(cur.Playing) {
		s.follow(m)
	}
	return nil
}

// follow 把光标移到正在播放的曲目上（它在本歌单里时）。
func (s *songsScreen) follow(m *Model) {
	if p := m.st.Playing; p != nil {
		s.list.Select(func(song netease.Song) bool { return song.ID == p.Song.ID })
	}
}

// body 产出正文快照：右栏为歌曲列表，左栏为在播曲目的封面与曲名。
func (s *songsScreen) body(m *Model) bodyView {
	// 整页提示只在什么都还没有时出现；之后刷新保留旧列表，失败原因放在标题旁。
	switch {
	case s.loading && s.list.Len() == 0:
		return bodyView{kind: bodyNotice, notice: "正在加载歌曲…"}
	case s.err != nil && s.list.Len() == 0:
		return bodyView{kind: bodyNotice, notice: s.failureText(), isErr: !s.offline}
	}
	note := fmt.Sprintf("%d 首", s.list.Len()) // 以实际拉回的列表为准，与下方行数一致
	if s.err != nil {
		note = s.failureText()
	}
	return bodyView{kind: bodySongs, songs: songsView{
		title:      s.playlist.Name,
		titleNote:  note,
		list:       songList(s.list, m.st.Playing, m.theme.Glyphs),
		nowPlaying: m.nowPlaying(),
	}}
}

func (s *songsScreen) reload(m *Model) tea.Cmd { return s.load(m) }

func (s *songsScreen) embedsCover() bool { return true }

// fetchSongsCmd 向后端请求歌单歌曲（在线歌单请求接口，本地歌单扫描目录）。
func fetchSongsCmd(c *ipc.Client, playlist netease.Playlist) tea.Cmd {
	playlistID := playlist.ID
	return func() tea.Msg {
		resp, err := c.Request(ipc.TGetSongs, ipc.GetSongsCmd{Playlist: playlist})
		if err != nil {
			return songsFetchedMsg{playlistID: playlistID, err: err}
		}
		var sm ipc.SongsMsg
		if err := resp.DecodeData(&sm); err != nil {
			return songsFetchedMsg{playlistID: playlistID, err: err}
		}
		msg := songsFetchedMsg{playlistID: playlistID, songs: sm.Songs, offline: sm.Offline}
		if sm.Err != "" {
			msg.err = errors.New(sm.Err)
		}
		return msg
	}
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
