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
