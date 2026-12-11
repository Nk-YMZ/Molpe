// 一级菜单：歌单列表——用户创建与收藏的在线歌单，其后是本地歌单（带标记）。

package ui

import (
	"errors"
	"fmt"
	"strconv"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// playlistsScreen 是一级菜单：用户创建与收藏的歌单，其后是本地歌单。
type playlistsScreen struct {
	list    listModel[netease.Playlist]
	loading bool  // 拉取进行中；已有列表时照常显示列表，不用加载提示盖住
	err     error // 在线部分失败的原因；本地歌单不受影响
	offline bool  // 失败是传输层的（断网或网易云不可达）
}

// playlistChangedMsg 后端通知某本地歌单的目录已重新扫描（见 songsScreen）。
type playlistChangedMsg struct{ playlistID int64 }

// playlistsFetchedMsg 歌单列表拉取结果；offline 为 true 表示失败是传输层的。
type playlistsFetchedMsg struct {
	playlists []netease.Playlist
	err       error
	offline   bool
}

// load 重拉歌单列表：本地歌单始终返回，在线歌单需要已登录。拉取失败不自动重试，
// 保留已有列表并显示原因，等用户按 r（唯一的探测）。
func (s *playlistsScreen) load(m *Model) tea.Cmd {
	s.loading = true // 上次失败的原因保留到结果到达，刷新期间提示不闪断
	return fetchPlaylistsCmd(m.srv)
}

// update 处理本页自己的消息：窗口尺寸、页面按键与拉取结果。
func (s *playlistsScreen) update(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(m)
	case tea.KeyPressMsg:
		return s.handleKey(m, msg)
	case playlistsFetchedMsg:
		s.loading, s.err, s.offline = false, msg.err, msg.offline
		s.list.SetItems(msg.playlists)
		s.resize(m)
		s.follow(m)
	}
	return nil
}

// handleKey 处理页面专属按键（全局按键已在壳里处理）：移动光标，回车进入歌单。
func (s *playlistsScreen) handleKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, m.keys.Up):
		s.list.Move(-1)
	case key.Matches(msg, m.keys.Down):
		s.list.Move(1)
	case key.Matches(msg, m.keys.Top):
		s.list.GoTop()
	case key.Matches(msg, m.keys.Bottom):
		s.list.GoBottom()
	case key.Matches(msg, m.keys.Enter):
		p, ok := s.list.Selected()
		if !ok {
			return nil
		}
		next, cmd := newSongsScreen(m, p)
		m.push(next)
		return cmd
	}
	return nil
}

func (s *playlistsScreen) stateApplied(*Model, ipc.State, ipc.State) tea.Cmd { return nil } // 歌单列表不随播放状态变化

// resize 按窗口排出列表可见行数；上方有提示行时让出一行。
func (s *playlistsScreen) resize(m *Model) {
	h := m.listHeight()
	if s.note(m) != "" {
		h--
	}
	s.list.SetHeight(max(1, h))
}

// describeErr 把在线部分的不可用说清楚并给出下一步：没网按 r 重试，未登录按 L 登录，
// 其他错误保留原因。断网启动时账号未经确认，只凭账号为空不能断定未登录，所以先看离线标记。
func (s *playlistsScreen) describeErr(m *Model) string {
	switch {
	case s.offline:
		return "网络不可用，按 r 重试"
	case m.st.Account == nil:
		return "未登录，按 L 登录后显示在线歌单"
	}
	return "获取在线歌单失败：" + s.err.Error() + "，按 r 重试"
}

// note 是列表上方的提示行：在线部分不可用而本地歌单可用时出现。
func (s *playlistsScreen) note(m *Model) string {
	if s.err == nil || s.list.Len() == 0 {
		return ""
	}
	return s.describeErr(m)
}

// follow 把光标移到当前队列歌单上：直接进入二级菜单（冷启动恢复）后按 b 返回时，
// 落在刚才那个歌单。
func (s *playlistsScreen) follow(m *Model) {
	if id := m.st.Queue.Playlist.ID; id != 0 {
		s.list.Select(func(p netease.Playlist) bool { return p.ID == id })
	}
}

func (s *playlistsScreen) body(m *Model) bodyView {
	// 离线与未登录是状态说明而非错误，按普通样式显示；其他失败才是错误。
	isErr := s.err != nil && !s.offline && m.st.Account != nil
	// 整页加载提示只在什么都还没有时出现；之后刷新保留旧列表，失败原因放在列表上方。
	if s.list.Len() == 0 {
		switch {
		case s.loading:
			return bodyView{kind: bodyNotice, notice: "正在加载歌单…"}
		case s.err != nil:
			return bodyView{kind: bodyNotice, notice: s.describeErr(m), isErr: isErr}
		}
	}
	return bodyView{kind: bodyList, list: playlistList(s.list, m.theme.Glyphs), note: s.note(m), isErr: isErr}
}

func (s *playlistsScreen) reload(m *Model) tea.Cmd { return s.load(m) }

func (s *playlistsScreen) embedsCover() bool { return false }

// fetchPlaylistsCmd 向后端请求歌单列表。
func fetchPlaylistsCmd(c *ipc.Client) tea.Cmd {
	return func() tea.Msg {
		resp, err := c.Request(ipc.TGetPlaylists, nil)
		if err != nil {
			return playlistsFetchedMsg{err: err}
		}
		var pm ipc.PlaylistsMsg
		if err := resp.DecodeData(&pm); err != nil {
			return playlistsFetchedMsg{err: err}
		}
		// 在线部分失败时本地歌单仍然有效，两者一起带回。
		msg := playlistsFetchedMsg{playlists: pm.Playlists, offline: pm.Offline}
		if pm.Err != "" {
			msg.err = errors.New(pm.Err)
		}
		return msg
	}
}

// playlistList 将歌单拍平为列式列表项：序号 / 标记（创建✎ / 收藏♥）/ 歌单名 / 曲目数（右列）。
func playlistList(l listModel[netease.Playlist], g Glyphs) listView {
	return l.snapshot(func(i int, p netease.Playlist) listItemView {
		mark := g.PlaylistStarred
		switch {
		case p.Dir != "":
			mark = g.PlaylistLocal
		case p.Created:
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
