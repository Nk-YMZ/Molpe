// 按键表：全部按键绑定只在这里定义一次，壳的按键分发、底部帮助行（helpLine）与
// ? 弹窗（helpGroups）都从这里取。新增按键 = 在 keyMap 加字段、在 defaultKeyMap 加一条绑定、
// 再按需登记进 helpLine 或 helpGroups；各处匹配仍按字段名引用 m.keys.X。

package ui

import "charm.land/bubbles/v2/key"

type keyMap struct {
	Up         key.Binding
	Down       key.Binding
	Top        key.Binding
	Bottom     key.Binding
	Enter      key.Binding
	Back       key.Binding
	Toggle     key.Binding
	SeekBack   key.Binding
	SeekFwd    key.Binding
	Next       key.Binding
	Prev       key.Binding
	PlayNext   key.Binding
	ModeCycle  key.Binding
	VolumeUp   key.Binding
	VolumeDown key.Binding
	Refresh    key.Binding // 全局刷新：前后端状态强制对齐（自救入口）
	Queue      key.Binding // 播放队列弹窗
	Delete     key.Binding // 弹窗内删除选中曲目
	Theme      key.Binding // 主题选择弹窗
	Quality    key.Binding // 音质选择弹窗
	Help       key.Binding // 快捷键说明弹窗
	Login      key.Binding // 进入登录页（二维码会话只在登录页开着期间存在）
	Detach     key.Binding // 转入后台：关闭界面，后端继续播放
	Quit       key.Binding
}

// defaultKeyMap 返回默认按键绑定；后续将支持在配置文件中覆盖。
// 帮助文本（键名、说明）同时用于底部帮助行与 ? 弹窗；成对的键（←/→、+/-、[ ]）
// 只在其中一个上写帮助文本，另一个留空，避免同一行出现两次。
func defaultKeyMap() keyMap {
	return keyMap{
		Up:         key.NewBinding(key.WithKeys("k", "up"), key.WithHelp("k/↑", "上移")),
		Down:       key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("j/↓", "下移")),
		Top:        key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "顶部")),
		Bottom:     key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "底部")),
		Enter:      key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "确认")),
		Back:       key.NewBinding(key.WithKeys("b", "esc"), key.WithHelp("b/esc", "返回")),
		Toggle:     key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "播放/暂停")),
		SeekBack:   key.NewBinding(key.WithKeys("left"), key.WithHelp("←/→", "快退/快进")),
		SeekFwd:    key.NewBinding(key.WithKeys("right")),
		Prev:       key.NewBinding(key.WithKeys("["), key.WithHelp("[ ]", "上一首/下一首")),
		Next:       key.NewBinding(key.WithKeys("]")),
		PlayNext:   key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "下一首播放")),
		ModeCycle:  key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "播放模式")),
		VolumeUp:   key.NewBinding(key.WithKeys("+", "="), key.WithHelp("+/-", "音量")),
		VolumeDown: key.NewBinding(key.WithKeys("-")),
		Refresh:    key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "刷新")),
		Queue:      key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "队列")),
		Delete:     key.NewBinding(key.WithKeys("delete", "ctrl+d"), key.WithHelp("del", "删除")),
		Theme:      key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "主题")),
		Quality:    key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "音质")),
		Help:       key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "帮助")),
		Login:      key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "登录")),
		Detach:     key.NewBinding(key.WithKeys("Q"), key.WithHelp("Q", "后台")),
		Quit:       key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "退出")),
	}
}

// helpLine 底部帮助行的内容与顺序：所有页面、弹窗打开时都是这一行，只放最常用
// 且猜不出来的键；其余按键都在 ? 弹窗里。
func (km keyMap) helpLine() []key.Binding {
	return []key.Binding{km.Prev, km.PlayNext, km.VolumeUp, km.Detach, km.Quit, km.Help}
}

// helpGroup 是 ? 弹窗里的一个分组。
type helpGroup struct {
	name string
	keys []key.Binding
}

// helpGroups 是 ? 弹窗的内容：按分组列出全部按键，顺序即显示顺序，键名与说明取各绑定的
// 帮助文本。新增按键时按归属加进对应分组即可（成对的键只列带帮助文本的那个）。
func (km keyMap) helpGroups() []helpGroup {
	return []helpGroup{
		{"通用", []key.Binding{km.Help, km.Quit, km.Detach, km.Refresh, km.VolumeUp, km.Quality, km.Theme, km.Login}},
		{"播放", []key.Binding{km.Toggle, km.Prev, km.SeekBack, km.ModeCycle, km.PlayNext, km.Queue, km.Delete}},
		{"浏览", []key.Binding{km.Up, km.Down, km.Top, km.Bottom, km.Enter, km.Back}},
	}
}
