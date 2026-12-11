package ui

import (
	"bufio"
	"errors"
	"net"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// 页面栈的基本流转：不论登录态都进一级菜单（本地歌单不依赖网络）；L 进登录页、esc 返回
// 并取消二维码会话；登录成功自动返回并重拉；回车进二级菜单、返回回到一级；登录态结论
// 变化时一级菜单重拉。
func TestNavigation(t *testing.T) {
	// 假后端：握手给空快照，收下的命令放进通道供断言。
	sock := filepath.Join(t.TempDir(), "x")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	commands := make(chan ipc.Message, 4)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = ipc.Encode(conn, ipc.NewMessage(0, ipc.TState, ipc.State{}))
		r := bufio.NewReader(conn)
		for {
			msg, err := ipc.Decode(r)
			if err != nil {
				return
			}
			commands <- msg
		}
	}()
	client, _, err := ipc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	m := Model{srv: client, keys: defaultKeyMap(), stack: []screen{checkingScreen{}}, width: 100, height: 30}
	_ = m.applyState(ipc.State{Checked: true})
	lists, ok := m.current().(*playlistsScreen)
	if !ok || !lists.loading {
		t.Fatal("首份快照后应进入一级菜单并开始加载，不等登录")
	}
	// 未登录：本地歌单照样列出，在线部分不可用的原因显示在列表上方。
	local := []netease.Playlist{{ID: 9, Name: "本地", Dir: "/tmp/x"}}
	m2, _ := m.Update(playlistsFetchedMsg{playlists: local, err: errors.New("未登录")})
	m = m2.(Model)
	lists = m.current().(*playlistsScreen)
	if lists.loading || lists.err == nil || lists.list.Len() != 1 || lists.body(&m).note != "未登录，按 L 登录后显示在线歌单" {
		t.Fatalf("未登录时应列出本地歌单并提示登录: %+v", lists)
	}
	// 断网（账号未确认）：原因说「网络不可用」而不是「未登录」；刷新中已有列表不被加载提示盖住。
	m2, _ = m.Update(playlistsFetchedMsg{playlists: local, err: errors.New("获取歌单列表（网络传输错误）"), offline: true})
	m = m2.(Model)
	lists = m.current().(*playlistsScreen)
	if lists.body(&m).note != "网络不可用，按 r 重试" {
		t.Fatalf("离线时应提示网络不可用: %q", lists.body(&m).note)
	}
	_ = lists.load(&m)
	if body := lists.body(&m); body.kind != bodyList || body.note == "" {
		t.Fatal("刷新时应保留已有列表，不用加载提示盖住")
	}
	lists.loading = false
	// 离线时 r 只是探测：不重拉页面；快照报告网络恢复时才重拉。
	m.st.Offline = true
	_ = m.globalRefresh()
	if lists.loading {
		t.Fatal("离线时按 r 不应立即重拉页面")
	}
	if m.note != "正在确认网络…" {
		t.Fatalf("探测期间应有提示回应按键: %q", m.note)
	}
	if msg := <-commands; msg.Type != ipc.TRefresh {
		t.Fatalf("按 r 仍应通知后端探测: %v", msg.Type)
	}
	_ = m.applyState(ipc.State{Checked: true, Offline: false})
	if !lists.loading || m.note != "" {
		t.Fatalf("网络恢复时页面应重拉并撤下探测提示: loading=%v note=%q", lists.loading, m.note)
	}
	lists.loading = false
	// L 进登录页（后端收到 login_start）；esc 返回并取消会话（收到 login_cancel）。
	_ = m.handleKey(qualityKey('L'))
	if !m.onLogin() || len(m.stack) != 2 {
		t.Fatal("L 应进入登录页")
	}
	if msg := <-commands; msg.Type != ipc.TLoginStart {
		t.Fatalf("进入登录页应创建二维码会话: %v", msg.Type)
	}
	_ = m.handleKey(qualityKey(tea.KeyEscape))
	if m.current() != lists {
		t.Fatal("登录页返回应回到一级菜单")
	}
	if msg := <-commands; msg.Type != ipc.TLoginCancel {
		t.Fatalf("离开登录页应取消二维码会话: %v", msg.Type)
	}
	// 登录成功：登录页自动返回，一级菜单重拉。
	m.push(&loginScreen{})
	_ = m.applyState(ipc.State{Checked: true, Account: &netease.Account{ID: 1}})
	if m.current() != lists || !lists.loading {
		t.Fatal("登录成功应自动返回并重拉歌单")
	}
	lists.loading = false
	lists.list.SetItems([]netease.Playlist{{ID: 1, Name: "歌单"}})
	// 登录态失效（账号消失）：一级菜单重拉，在线部分随之撤下。
	_ = m.applyState(ipc.State{Checked: true})
	if !lists.loading {
		t.Fatal("登录态结论变化时一级菜单应重拉")
	}
	lists.loading = false
	_ = m.handleKey(qualityKey(tea.KeyEnter))
	songs, ok := m.current().(*songsScreen)
	if !ok || songs.playlist.ID != 1 || !songs.loading || len(m.stack) != 2 {
		t.Fatal("回车应进入二级菜单并开始加载歌曲")
	}
	_ = m.handleKey(qualityKey(tea.KeyEscape))
	if m.current() != lists || len(m.stack) != 1 || !lists.loading {
		t.Fatal("返回应回到一级菜单并重新拉取（切换到的页面总是最新状态）")
	}
}

// TestRestoreEntersPlaylist 冷启动恢复的待播曲目带着歌单身份时，登录确认后直接进入该歌单的
// 二级菜单，一级菜单拉到歌单后光标落在该歌单上；没有歌单身份则停在一级菜单。
func TestRestoreEntersPlaylist(t *testing.T) {
	loggedIn := func(playlist netease.Playlist) Model {
		m := Model{keys: defaultKeyMap(), stack: []screen{checkingScreen{}}, width: 100, height: 30, lyricLines: 5, lyricGapAbove: 1, lyricGapBelow: 1, playbackGapBelow: 1}
		st := ipc.State{Checked: true, Account: &netease.Account{ID: 1}, Playing: &ipc.Playing{Song: netease.Song{ID: 3}}}
		st.Queue.Playlist = playlist
		_ = m.applyState(st)
		return m
	}
	if m := loggedIn(netease.Playlist{}); len(m.stack) != 1 {
		t.Fatal("没有歌单身份时应停在一级菜单")
	}
	m := loggedIn(netease.Playlist{ID: 7, Name: "歌单", TrackCount: 5})
	songs, ok := m.current().(*songsScreen)
	if !ok || songs.playlist.ID != 7 || len(m.stack) != 2 {
		t.Fatalf("有待播曲目时应直接进入其所在歌单: %T %+v", m.current(), songs)
	}
	// 一级菜单在栈底：它的拉取结果必须在歌曲页之下照常送达，否则返回后永远“正在加载歌单”。
	lists := m.stack[0].(*playlistsScreen)
	next, _ := m.Update(playlistsFetchedMsg{playlists: []netease.Playlist{{ID: 5, Name: "甲"}, {ID: 7, Name: "乙"}}})
	m = next.(Model)
	if lists.loading || lists.list.Len() != 2 || lists.list.cursor != 1 {
		t.Fatalf("栈底的一级菜单应收到歌单并把光标落在当前歌单上: loading=%v n=%d cursor=%d",
			lists.loading, lists.list.Len(), lists.list.cursor)
	}
	if lists.list.height <= 0 || songs.list.height <= 0 {
		t.Fatal("进栈的页面应按当前窗口尺寸排好列表高度")
	}
}

// 播放节拍（进度线 + 音符动画）只在播放中安排：暂停、加载中、无播放都不启动，暂停后链式节拍自然终止。
func TestPlayTickOnlyWhenPlaying(t *testing.T) {
	m := &Model{st: ipc.State{Playing: &ipc.Playing{}}}
	if m.schedulePlayTick() == nil {
		t.Fatal("播放中应安排节拍")
	}
	m.playTicking, m.st.Paused = false, true
	if m.schedulePlayTick() != nil {
		t.Fatal("暂停时不应安排节拍")
	}
	m.st.Paused, m.st.Loading = false, true
	if m.schedulePlayTick() != nil {
		t.Fatal("加载中不应安排节拍")
	}
}
