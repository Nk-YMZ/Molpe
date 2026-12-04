package ui

import "testing"

func newTestList(n, height int) listModel[string] {
	items := make([]string, n)
	for i := range items {
		items[i] = "item"
	}
	l := listModel[string]{height: height}
	l.SetItems(items)
	return l
}

func TestListMoveClamp(t *testing.T) {
	l := newTestList(5, 0)

	l.Move(-1)
	if l.cursor != 0 {
		t.Errorf("向上越界: cursor=%d", l.cursor)
	}
	l.Move(3)
	if l.cursor != 3 {
		t.Errorf("向下移动: cursor=%d, 期望 3", l.cursor)
	}
	l.Move(10)
	if l.cursor != 4 {
		t.Errorf("向下越界: cursor=%d, 期望 4", l.cursor)
	}
}

func TestListScrollKeepsCursorVisible(t *testing.T) {
	l := newTestList(10, 3)

	l.GoBottom()
	if l.cursor != 9 || l.offset != 7 {
		t.Errorf("GoBottom: cursor=%d offset=%d, 期望 9/7", l.cursor, l.offset)
	}
	l.GoTop()
	if l.cursor != 0 || l.offset != 0 {
		t.Errorf("GoTop: cursor=%d offset=%d, 期望 0/0", l.cursor, l.offset)
	}
	l.Move(5)
	if l.offset != 3 {
		t.Errorf("移动后 offset=%d, 期望 3", l.offset)
	}
	l.Move(-2)
	if l.offset != 3 {
		t.Errorf("光标仍可见时 offset 不应变化: offset=%d", l.offset)
	}
}

func TestListSelect(t *testing.T) {
	l := newTestList(5, 0)
	l.items[3] = "target"
	if !l.Select(func(s string) bool { return s == "target" }) || l.cursor != 3 {
		t.Fatal("Select 应定位到匹配项")
	}
	if l.Select(func(string) bool { return false }) || l.cursor != 3 {
		t.Fatal("无匹配时 Select 应保持光标不动")
	}
}

func TestListEmpty(t *testing.T) {
	l := newTestList(0, 5)
	if _, ok := l.Selected(); ok {
		t.Fatal("空列表不应有选中项")
	}
	l.Move(1) // 不应 panic
	l.GoBottom()
	if _, ok := l.Selected(); ok {
		t.Fatal("空列表操作后仍不应有选中项")
	}
}
