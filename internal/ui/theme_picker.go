// 主题选择弹窗：合并内置与扩展主题，确认后重建样式并通知后端持久化主题名。

package ui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
)

// themePickerMaxRows 主题选择弹窗可见行数上限。
const themePickerMaxRows = 12

// themePickerWidth 主题选择弹窗内容宽度（字符数）。
const themePickerWidth = 32

// themePicker 主题选择弹窗。打开时合并内置主题并重新扫描扩展主题目录，
// 因此修改扩展主题文件后重新打开或再次选中即可生效。
type themePicker struct {
	popupBase
	list listModel[string]
}

// themePickerHeight 计算弹窗可见行数。
func themePickerHeight(screenHeight int) int {
	return max(3, min(themePickerMaxRows, screenHeight-6))
}

// open 合并内置/扩展主题，光标定位到当前主题；读取主题目录失败时提示并放弃打开。
func (p *themePicker) open(m *Model) bool {
	names, err := ListThemes(m.dirs.Config)
	if err != nil {
		m.errNote = err.Error()
		return false
	}
	p.list.SetItems(names)
	p.list.SetHeight(themePickerHeight(m.height))
	p.list.Select(func(n string) bool { return n == m.themeName })
	return true
}

func (p *themePicker) resize(m *Model) {
	p.list.SetHeight(themePickerHeight(m.height))
}

// handleKey 处理弹窗自己的按键：移动光标、回车应用主题。
// 关闭（t/esc/b）与退出键由壳统一处理。
func (p *themePicker) handleKey(m *Model, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Up):
		p.list.Move(-1)
	case key.Matches(msg, m.keys.Down):
		p.list.Move(1)
	case key.Matches(msg, m.keys.Top):
		p.list.GoTop()
	case key.Matches(msg, m.keys.Bottom):
		p.list.GoBottom()
	case key.Matches(msg, m.keys.Enter):
		name, ok := p.list.Selected()
		p.setOpen(false)
		if !ok {
			return nil, true
		}
		return m.applyTheme(name), true
	default:
		return nil, false
	}
	return nil, true
}

// applyTheme 加载并应用主题：重建样式并通知后端持久化主题名
// （配置文件由后端统一写回，避免前后端双写互相覆盖）。
// 列表项在快照时按主题符号重建，无需额外刷新。
func (m *Model) applyTheme(name string) tea.Cmd {
	t, err := LoadTheme(m.dirs.Config, name)
	if err != nil {
		return m.setNote("主题加载失败："+err.Error(), true)
	}
	m.theme = t
	m.themeName = name
	m.sty = newStyles(t)
	m.refreshCoverArt()
	_ = m.srv.Send(ipc.TSetTheme, ipc.ThemeCmd{Name: name})
	return m.setNote("已切换主题："+name, false)
}

func (p *themePicker) snapshot(*Model) popupSnapshot {
	return listPopupView{
		title:    "选择主题",
		maxInner: themePickerWidth - 4,
		list:     p.list.snapshot(func(_ int, name string) listItemView { return listItemView{primary: name} }),
	}
}
