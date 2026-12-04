// 弹窗的壳层管线：壳只通过 popup 接口与各弹窗交互，开关、互斥、按键分发、
// 窗口变化与状态通知都只在这里写一次；新增弹窗 = 一个实现接口的文件 + popups() 登记。
// 各弹窗自己的准备、按键、可见高度与快照在各自文件，渲染在 popups_view.go 与各 *_view.go。

package ui

import (
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
)

// popup 是弹窗的统一接口。壳在任何时刻最多打开一个弹窗，经 popups() 找到打开者
// 后把消息分发给它；q/Q 与 esc/b 由壳统一处理，不经过弹窗。
type popup interface {
	// open 打开前的准备：按窗口算可见高度、定位光标、重建内容。返回 false 表示
	// 准备失败、不打开（调用方已给出提示）。开关状态由壳维护，这里不设。
	open(m *Model) bool
	// handleKey 处理弹窗打开时的按键，返回需执行的命令；handled 为 false 表示
	// 该键不属于本弹窗，壳继续按全局键处理（切歌、音量、其他弹窗的触发键照常生效）。
	handleKey(m *Model, msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool)
	// resize 窗口尺寸变化时重算可见高度。
	resize(m *Model)
	// snapshot 产出弹窗的纯数据快照，渲染层据此画出整屏内容。
	snapshot(m *Model) popupSnapshot
	popupState
}

// popupState 是弹窗开关状态的读写，由 popupBase 提供，弹窗内嵌后即满足。
type popupState interface {
	isOpen() bool
	setOpen(bool)
}

// popupBase 承担弹窗的开关状态；各弹窗内嵌后只需实现 open/handleKey/resize/snapshot。
type popupBase struct{ opened bool }

func (p *popupBase) isOpen() bool   { return p.opened }
func (p *popupBase) setOpen(v bool) { p.opened = v }

// popupSnapshot 是弹窗的纯数据快照；render 把它画成整屏内容（含边框、阴影与居中），
// 占满 width×height。由各弹窗的 snapshot 产出，壳的 renderRoot 只调 render、不区分弹窗。
type popupSnapshot interface {
	render(sty styles, width, height int) string
}

// stateAware 由需要跟随后端状态变化的弹窗额外实现：每次状态快照应用后被通知
// （目前只有队列弹窗：重建行，播放停止时关闭）。
type stateAware interface {
	stateApplied(m *Model, st ipc.State)
}

// popups 列出全部弹窗，即弹窗的登记处，顺序即查找打开者的顺序。
// 元素是指向当前 Model 副本的指针，只在单次消息处理内有效，不得保存。
func (m *Model) popups() []popup {
	return []popup{&m.helpPopup, &m.queuePopup, &m.themePicker, &m.qualityPicker}
}

// openPopup 返回当前打开的弹窗；没有时为 nil。
func (m *Model) openPopup() popup {
	for _, p := range m.popups() {
		if p.isOpen() {
			return p
		}
	}
	return nil
}

// closePopups 关闭全部弹窗（任一时刻最多一个处于打开状态）。
func (m *Model) closePopups() {
	for _, p := range m.popups() {
		p.setOpen(false)
	}
}

// togglePopup 是弹窗的统一开关：p 已打开则关闭；否则关闭其他弹窗，准备后打开 p。
// 各弹窗的触发键都经由此处，再按一次即关闭。
func (m *Model) togglePopup(p popup) {
	was := p.isOpen()
	m.closePopups()
	if !was && p.open(m) {
		p.setOpen(true)
	}
}
