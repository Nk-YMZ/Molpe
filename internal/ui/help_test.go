package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
)

// ? 在任何页面都能打开帮助弹窗并列出全部分组；esc 关闭；其他弹窗打开时按 ? 切到帮助；
// 小窗口下可滚动且不会滚过头。
func TestHelpPopup(t *testing.T) {
	m := Model{keys: defaultKeyMap(), stack: []screen{&loginScreen{}}, width: 80, height: 40}
	m.handleKey(qualityKey('?'))
	if !m.helpPopup.isOpen() {
		t.Fatal("? 应打开帮助弹窗")
	}
	out := strip(m.buildViewState().popup.render(testStyles(), m.width, m.height-1))
	for _, text := range []string{"快捷键", "通用", "播放", "浏览", "k/↑", "[ ]", "帮助"} {
		if !strings.Contains(out, text) {
			t.Fatalf("帮助弹窗缺少 %q:\n%s", text, out)
		}
	}
	m.handleKey(qualityKey(tea.KeyEscape))
	if m.helpPopup.isOpen() {
		t.Fatal("esc 应关闭帮助弹窗")
	}

	m.stack = []screen{&playlistsScreen{}}
	m.st.Playing = &ipc.Playing{}
	m.handleKey(qualityKey('l'))
	m.handleKey(qualityKey('?'))
	if !m.helpPopup.isOpen() || m.queuePopup.isOpen() {
		t.Fatal("队列弹窗打开时按 ? 应切到帮助弹窗")
	}

	// 矮窗口下每栏限高、可滚动，G 到底且不滚过头（最长一栏 8 行，可见 6 行）。
	small := Model{keys: defaultKeyMap(), stack: []screen{&loginScreen{}}, width: 80, height: 12}
	small.handleKey(qualityKey('?'))
	small.handleKey(qualityKey('G'))
	if small.helpPopup.offset != small.helpPopup.rows()-small.helpPopup.height {
		t.Fatalf("G 应滚到底: offset=%d rows=%d height=%d", small.helpPopup.offset, small.helpPopup.rows(), small.helpPopup.height)
	}
}
