// 音质选择弹窗：五档音质，确认后由后端校验、持久化并按原进度重载当前歌曲。

package ui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

type qualityPicker struct {
	open bool
	list listModel[string]
}

func qualityPickerHeight(height int) int {
	return max(1, min(len(netease.QualityLevels()), height-10))
}

func (m *Model) openQualityPicker() {
	m.quality.list.SetItems(netease.QualityLevels())
	m.quality.list.SetHeight(qualityPickerHeight(m.height))
	m.quality.list.Select(func(level string) bool { return level == m.st.Quality })
	m.popup.open, m.picker.open = false, false
	m.quality.open = true
}

func (m *Model) updateQualityPicker(msg tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := m.quitKey(msg); ok {
		return cmd
	}
	switch {
	case key.Matches(msg, m.keys.Quality), key.Matches(msg, m.keys.Back):
		m.quality.open = false
	case key.Matches(msg, m.keys.Up):
		m.quality.list.Move(-1)
	case key.Matches(msg, m.keys.Down):
		m.quality.list.Move(1)
	case key.Matches(msg, m.keys.Top):
		m.quality.list.GoTop()
	case key.Matches(msg, m.keys.Bottom):
		m.quality.list.GoBottom()
	case key.Matches(msg, m.keys.Enter):
		level, ok := m.quality.list.Selected()
		if !ok {
			return nil
		}
		if err := m.srv.Send(ipc.TSetQuality, ipc.QualityCmd{Quality: level}); err != nil {
			return m.setNote("切换音质失败："+err.Error(), true)
		}
		m.quality.open = false
	}
	return nil
}
