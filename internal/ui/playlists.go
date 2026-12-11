// 一级菜单：歌单列表——用户创建与收藏的在线歌单，其后是本地歌单（带标记）。

package ui

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// playlistsScreen 是一级菜单：用户创建与收藏的歌单，其后是本地歌单。
type playlistsScreen struct {
	list    listModel[netease.Playlist]
	loading bool
	err     error // 在线部分失败的原因（未登录或网络错误）；本地歌单不受影响
}

// playlistChangedMsg 后端通知某本地歌单的目录已重新扫描（见 songsScreen）。
type playlistChangedMsg struct{ playlistID int64 }

// playlistsFetchedMsg 歌单列表拉取结果。
type playlistsFetchedMsg struct {
	playlists []netease.Playlist
	err       error
}

// playlistsRetryMsg 歌单列表拉取失败后的自动重试定时器到期。
type playlistsRetryMsg struct{}

// fetchRetryInterval 歌单/歌曲拉取失败后的自动重试间隔：重试本身即网络探测，
// 网络恢复后最多一个间隔内自动加载。
const fetchRetryInterval = 5 * time.Second

// load 重拉歌单列表：本地歌单始终返回，在线歌单需要已登录。
func (s *playlistsScreen) load(m *Model) tea.Cmd {
	s.loading, s.err = true, nil
	return fetchPlaylistsCmd(m.srv)
}

// update 处理本页自己的消息：窗口尺寸、页面按键、拉取结果与重试定时器。
func (s *playlistsScreen) update(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(m)
	case tea.KeyPressMsg:
		return s.handleKey(m, msg)
	case playlistsFetchedMsg:
		s.loading, s.err = false, msg.err
		s.list.SetItems(msg.playlists)
		s.resize(m)
		s.follow(m)
		// 已登录却拿不到在线歌单多为网络抖动，自动重试；未登录则等用户登录或按 r。
		if msg.err != nil && m.st.Account != nil {
			return tea.Tick(fetchRetryInterval, func(time.Time) tea.Msg { return playlistsRetryMsg{} })
		}
	case playlistsRetryMsg:
		// 已成功、正在拉取或已有新失败（新定时器已安排）时不重复发起。
		if s.err == nil || s.loading {
			return nil
		}
		return s.load(m)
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

// describeErr 把在线部分的失败原因说清楚：未登录与网络错误分别给出下一步。
func (s *playlistsScreen) describeErr(m *Model) string {
	if m.st.Account == nil {
		return "未登录，按 L 登录后显示在线歌单"
	}
	return "获取在线歌单失败：" + s.err.Error() + "，自动重试中（按 r 立即刷新）"
}

// note 是列表上方的提示行：只在本地歌单可用、在线部分不可用时出现。
func (s *playlistsScreen) note(m *Model) string {
	if s.loading || s.err == nil || s.list.Len() == 0 {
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
	switch {
	case s.loading:
		return bodyView{kind: bodyNotice, notice: "正在加载歌单…"}
	case s.err != nil && s.list.Len() == 0:
		return bodyView{kind: bodyNotice, notice: s.describeErr(m), isErr: m.st.Account != nil}
	}
	return bodyView{kind: bodyList, list: playlistList(s.list, m.theme.Glyphs), note: s.note(m), isErr: m.st.Account != nil}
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
		if pm.Err != "" {
			return playlistsFetchedMsg{err: errors.New(pm.Err)}
		}
		return playlistsFetchedMsg{playlists: pm.Playlists}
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
