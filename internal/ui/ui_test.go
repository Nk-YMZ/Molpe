package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// 页面栈的基本流转：未登录进登录页；登录后进一级菜单；回车进二级菜单、返回回到一级；
// 登录态失效时从任何页面回到登录页。
func TestNavigation(t *testing.T) {
	m := Model{keys: defaultKeyMap(), stack: []screen{checkingScreen{}}}
	_ = m.applyState(ipc.State{Checked: true})
	if !m.onLogin() {
		t.Fatal("未登录应进入登录页")
	}
	_ = m.applyState(ipc.State{Checked: true, Account: &netease.Account{ID: 1}})
	lists, ok := m.current().(*playlistsScreen)
	if !ok || !lists.loading {
		t.Fatal("登录后应进入一级菜单并开始加载歌单")
	}
	lists.loading = false
	lists.list.SetItems([]netease.Playlist{{ID: 1, Name: "歌单"}})
	_ = m.handleKey(qualityKey(tea.KeyEnter))
	songs, ok := m.current().(*songsScreen)
	if !ok || songs.playlist.ID != 1 || !songs.loading || len(m.stack) != 2 {
		t.Fatal("回车应进入二级菜单并开始加载歌曲")
	}
	_ = m.handleKey(qualityKey(tea.KeyEscape))
	if m.current() != lists || len(m.stack) != 1 {
		t.Fatal("返回应回到一级菜单")
	}
	m.push(songs)
	_ = m.applyState(ipc.State{Checked: true})
	if !m.onLogin() || len(m.stack) != 1 {
		t.Fatal("登录态失效应从任何页面回到登录页")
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
