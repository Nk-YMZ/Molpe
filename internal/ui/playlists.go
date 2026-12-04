// 一级菜单：歌单列表。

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

// playlistsScreen 是一级菜单：用户创建与收藏的歌单。
type playlistsScreen struct {
	list    listModel[netease.Playlist]
	loading bool
	err     error
}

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

// load 重拉歌单列表（未登录不发请求）；失败后自动重试直到成功。
func (s *playlistsScreen) load(m *Model) tea.Cmd {
	if m.st.Account == nil {
		return nil
	}
	s.loading, s.err = true, nil
	return fetchPlaylistsCmd(m.srv)
}

// update 处理本页自己的消息：窗口尺寸、页面按键、拉取结果与重试定时器。
func (s *playlistsScreen) update(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.list.SetHeight(m.listHeight())
	case tea.KeyPressMsg:
		return s.handleKey(m, msg)
	case playlistsFetchedMsg:
		s.loading, s.err = false, msg.err
		if msg.err != nil {
			return tea.Tick(fetchRetryInterval, func(time.Time) tea.Msg { return playlistsRetryMsg{} })
		}
		s.list.SetItems(msg.playlists)
		s.follow(m)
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
	case s.err != nil:
		return bodyView{kind: bodyNotice, notice: s.err.Error() + "，自动重试中（按 r 立即刷新）", isErr: true}
	}
	return bodyView{kind: bodyList, list: playlistList(s.list, m.theme.Glyphs)}
}

func (s *playlistsScreen) reload(m *Model) tea.Cmd { return s.load(m) }

func (s *playlistsScreen) help(m *Model) []key.Binding {
	return []key.Binding{m.keys.Up, m.keys.Down, m.keys.Enter, m.keys.Quality, m.keys.SeekBack, m.keys.Next, m.keys.Prev,
		m.keys.ModeCycle, m.keys.Queue, m.keys.Theme, m.keys.VolumeUp, m.keys.Refresh}
}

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
