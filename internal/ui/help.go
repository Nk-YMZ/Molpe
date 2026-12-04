// 快捷键说明弹窗：按分组列出全部按键，内容来自 keys.go 的登记表 helpGroups；
// 行数超过可见高度时上下滚动。开关与按键分发经 popup 接口（见 popup.go），
// 任何页面按 ? 都能打开，弹窗打开时按 ? 也能切到它。

package ui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// helpMaxRows 弹窗可见行数上限（含分组标题与空行），超出时滚动显示；
// 目前登记表共 25 行，36 行以上的终端一屏放下。
const helpMaxRows = 30

// helpWidth 弹窗内容宽度（字符数）。
const helpWidth = 40

type helpPopup struct {
	popupBase
	rows   []helpRow // 全部行：分组标题、空行与按键条目
	offset int       // 滚动窗口首行在 rows 中的下标
	height int       // 可见行数
}

// open 按登记表展开全部行（分组之间空一行），从头显示。
func (p *helpPopup) open(m *Model) bool {
	p.rows = p.rows[:0]
	for _, g := range m.keys.helpGroups() {
		if len(p.rows) > 0 {
			p.rows = append(p.rows, helpRow{})
		}
		p.rows = append(p.rows, helpRow{group: g.name})
		for _, b := range g.keys {
			h := b.Help()
			p.rows = append(p.rows, helpRow{keys: h.Key, desc: h.Desc})
		}
	}
	p.height = helpHeight(m.height)
	p.offset = 0
	return true
}

// helpHeight 可见行数：弹窗外框（标题、分隔线、边框、阴影）占 5 行，
// 帮助行占 1 行，其余都给内容。
func helpHeight(screenHeight int) int {
	return max(5, min(helpMaxRows, screenHeight-6))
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
		p.offset = len(p.rows)
	default:
		return nil, false
	}
	p.clamp()
	return nil, true
}

// clamp 把滚动窗口收拢到行范围内。
func (p *helpPopup) clamp() {
	p.offset = min(max(0, p.offset), max(0, len(p.rows)-p.height))
}

// snapshot 带上全部行与滚动窗口；键名列宽由渲染层按全部条目测量，滚动时不跳。
func (p *helpPopup) snapshot(*Model) popupSnapshot {
	return helpView{rows: p.rows, offset: p.offset, height: p.height}
}
