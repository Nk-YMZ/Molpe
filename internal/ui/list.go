// 列表控件：纯键盘操作的滚动列表，直接持有条目数据，提供光标移动、滚动跟随与按条件定位。

package ui

// listModel 是纯键盘操作的简单滚动列表，直接持有条目数据；
// 渲染项（listItemView）在快照时由条目转换得到，数据只存这一份。
type listModel[T any] struct {
	items  []T
	cursor int
	offset int
	height int // 可见行数，<=0 表示不限制
}

// SetItems 替换全部条目，光标与滚动位置回到开头。
func (l *listModel[T]) SetItems(items []T) {
	l.items = items
	l.cursor = 0
	l.offset = 0
}

// Items 返回条目切片本身（不做拷贝）：点歌时把整份歌单交给后端。
func (l *listModel[T]) Items() []T { return l.items }

// SetHeight 设置可见行数（<=0 表示不限制），光标保持在可见范围内。
func (l *listModel[T]) SetHeight(h int) {
	l.height = h
	l.clamp()
}

// Selected 返回光标所在的条目；列表为空时 ok 为 false。
func (l listModel[T]) Selected() (item T, ok bool) {
	if len(l.items) == 0 {
		return item, false
	}
	return l.items[l.cursor], true
}

func (l listModel[T]) Len() int { return len(l.items) }

// Move
// Move 将光标移动 delta 行（可为负），并保证光标在可见范围内。
func (l *listModel[T]) Move(delta int) {
	l.cursor += delta
	l.clamp()
}

// GoTop / GoBottom 光标跳到开头 / 末尾。
func (l *listModel[T]) GoTop() {
	l.cursor = 0
	l.clamp()
}

func (l *listModel[T]) GoBottom() {
	l.cursor = len(l.items) - 1
	l.clamp()
}

// SetCursor 将光标定位到指定下标（越界时收拢到边界）。
func (l *listModel[T]) SetCursor(i int) {
	l.cursor = i
	l.clamp()
}

// Select 将光标移到第一个满足 pred 的条目；没有时保持不动并返回 false。
func (l *listModel[T]) Select(pred func(T) bool) bool {
	for i, it := range l.items {
		if pred(it) {
			l.SetCursor(i)
			return true
		}
	}
	return false
}

// snapshot 把条目逐个转换为渲染项，并带上光标与滚动窗口供渲染层消费。
func (l listModel[T]) snapshot(convert func(i int, item T) listItemView) listView {
	items := make([]listItemView, len(l.items))
	for i, it := range l.items {
		items[i] = convert(i, it)
	}
	return listView{items: items, cursor: l.cursor, offset: l.offset, height: l.height}
}

// clamp 把光标收拢到条目范围内，并调整滚动窗口使光标可见。
func (l *listModel[T]) clamp() {
	if n := len(l.items); n == 0 {
		l.cursor, l.offset = 0, 0
		return
	} else {
		if l.cursor < 0 {
			l.cursor = 0
		}
		if l.cursor > n-1 {
			l.cursor = n - 1
		}
	}
	if l.height <= 0 {
		l.offset = 0
		return
	}
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+l.height {
		l.offset = l.cursor - l.height + 1
	}
}
