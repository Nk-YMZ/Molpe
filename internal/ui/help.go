// 快捷键说明弹窗：每个分组一栏横向排布列出全部按键，内容来自 keys.go 的登记表 helpGroups；
// 栏内行数超过可见高度时上下滚动（各栏共用窗口）。开关与按键分发经 popup 接口（见 popup.go），
// 任何页面按 ? 都能打开，弹窗打开时按 ? 也能切到它。

package ui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// helpMaxRows 每栏可见行数上限（含分组标题），超出时滚动显示；
// 有意限制高度，让弹窗保持与屏幕比例相称的横向长方形。
const helpMaxRows = 10

type helpPopup struct {
	popupBase
	groups []helpGroup // 各栏内容，打开时取自登记表
	offset int         // 滚动窗口首行（各栏共用）
	height int         // 每栏可见行数
}

// open 取登记表作为各栏内容，从头显示。
func (p *helpPopup) open(m *Model) bool {
	p.groups = m.keys.helpGroups()
	p.height = helpHeight(m.height)
	p.offset = 0
	return true
}

// helpHeight 每栏可见行数：弹窗外框（标题、分隔线、边框）占 4 行，帮助行占 1 行，
// 其余给内容。
func helpHeight(screenHeight int) int {
	return max(3, min(helpMaxRows, screenHeight-5))
}

// rows 是最长一栏的行数（含分组标题），即滚动范围。
func (p *helpPopup) rows() int {
	n := 0
	for _, g := range p.groups {
		n = max(n, len(g.keys)+1)
	}
	return n
}

func (p *helpPopup) resize(m *Model) {
	p.height = helpHeight(m.height)
	p.clamp()
}

// handleKey 处理弹窗自己的按键：上下滚动一行，g/G 到顶/到底。关闭（?/esc/b）由壳统一处理。
func (p *helpPopup) handleKey(m *Model, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Up):
		p.offset--
	case key.Matches(msg, m.keys.Down):
		p.offset++
	case key.Matches(msg, m.keys.Top):
		p.offset = 0
	case key.Matches(msg, m.keys.Bottom):
		p.offset = p.rows()
	default:
		return nil, false
	}
	p.clamp()
	return nil, true
}

// clamp 把滚动窗口收拢到行范围内。
func (p *helpPopup) clamp() {
	p.offset = min(max(0, p.offset), max(0, p.rows()-p.height))
}

// snapshot 带上各栏内容与滚动窗口；栏宽由渲染层测量。
func (p *helpPopup) snapshot(*Model) popupSnapshot {
	return helpView{groups: p.groups, offset: p.offset, height: p.height}
}
