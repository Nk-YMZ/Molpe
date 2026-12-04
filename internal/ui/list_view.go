// 列表的渲染：等宽列网格（光标 / 序号 / 标记 / 主文本 / 次文本 / 右列），
// 列宽按可见项测量，整块限宽并在宽屏下水平居中。

package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// listItemView 列表项快照：按等宽列网格渲染
// （光标 / 序号 / 标记 / 主文本列 / 次文本列 / 右列），
// 切片直接引用交互层的数据，不做拷贝。
type listItemView struct {
	index     string // 序号（右对齐，微光），可为空
	marker    string // 前置标记（如歌单的创建/收藏符号），可为空
	current   bool   // 当前播放曲目的标记独立高亮
	primary   string // 主文本（歌名、歌单名）
	secondary string // 次文本（艺术家），弱化显示，可为空
	right     string // 右列（时长、曲目数），微光显示，可为空
}

// listView 列表快照。
type listView struct {
	items  []listItemView
	cursor int
	offset int
	height int // 可见行数，<=0 表示不限制
}

// listMaxWidth 列表块最大宽度；宽屏时列表块居中、两侧留白，避免铺满整行。
const listMaxWidth = 72

// listGeom 列式列表的几何参数：各列宽度、块总宽与水平居中缩进。
type listGeom struct {
	cursorW, indexW, markerW int
	nameW, artistW, rightW   int
	blockW, indent           int
}

// padLeft / padRight 按显示宽度补齐空格。
func padLeft(s string, w int) string {
	if d := w - ansi.StringWidth(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

func padRight(s string, w int) string {
	if d := w - ansi.StringWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// measureList 计算可见项的列宽与块宽：列宽取可见项内容的最大值
// （受剩余空间约束，主文本优先、次文本过窄则整列舍弃）；
// 块宽不超过 listMaxWidth，居中缩进由块宽与窗口宽度决定。
func measureList(vis []listItemView, sty styles, width int) listGeom {
	g := listGeom{cursorW: ansi.StringWidth(sty.glyphs.Cursor)}
	nameMax, artistMax := 0, 0
	for _, it := range vis {
		g.indexW = max(g.indexW, ansi.StringWidth(it.index))
		g.markerW = max(g.markerW, ansi.StringWidth(it.marker))
		nameMax = max(nameMax, ansi.StringWidth(it.primary))
		artistMax = max(artistMax, ansi.StringWidth(it.secondary))
		g.rightW = max(g.rightW, ansi.StringWidth(it.right))
	}
	avail := width
	if avail <= 0 || avail > listMaxWidth {
		avail = listMaxWidth
	}
	avail -= g.cursorW
	if g.indexW > 0 {
		avail -= g.indexW + 1
	}
	if g.markerW > 0 {
		avail -= g.markerW + 1
	}
	if g.rightW > 0 {
		avail -= g.rightW + 3
	}
	nameCap := avail
	if artistMax > 0 {
		nameCap = max(12, avail*3/5)
	}
	g.nameW = max(0, min(nameMax, nameCap, avail))
	if artistMax > 0 {
		g.artistW = min(artistMax, avail-g.nameW-3)
		if g.artistW < 6 {

			g.artistW = 0
			g.nameW = max(0, min(nameMax, avail))
		}
	}
	g.blockW = g.cursorW
	if g.indexW > 0 {
		g.blockW += g.indexW + 1
	}
	if g.markerW > 0 {
		g.blockW += g.markerW + 1
	}
	g.blockW += g.nameW
	if g.artistW > 0 {
		g.blockW += 3 + g.artistW
	}
	if g.rightW > 0 {
		g.blockW += 3 + g.rightW
	}
	if width > g.blockW {
		g.indent = (width - g.blockW) / 2
	}
	return g
}

// listIndent 返回列表块水平居中的缩进量（供正文标题与列表块左缘对齐）。
func listIndent(l listView, sty styles, width int) int {
	if len(l.items) == 0 {
		return 0
	}
	end := len(l.items)
	if l.height > 0 && l.offset+l.height < end {
		end = l.offset + l.height
	}
	return measureList(l.items[l.offset:end], sty, width).indent
}

// renderList 渲染等宽列网格列表：光标 / 序号 / 标记 / 主文本列 / 次文本列 / 右列，
// 整块限宽并在宽屏下水平居中；序号、标记、右列为微光，次文本弱化，
// 选中行光标与主文本用主强调色加粗。窗口尺寸未知（width<=0）时按最大宽度排版。
func renderList(l listView, sty styles, width int) string {
	if len(l.items) == 0 {
		return sty.Faint.Render("（空）")
	}
	end := len(l.items)
	if l.height > 0 && l.offset+l.height < end {
		end = l.offset + l.height
	}
	vis := l.items[l.offset:end]
	g := measureList(vis, sty, width)
	indent := strings.Repeat(" ", g.indent)
	var b strings.Builder
	for i, it := range vis {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(indent)
		idx := l.offset + i
		mainStyle := sty.Item
		cursor := sty.cursorBlank
		if idx == l.cursor {
			mainStyle = sty.Selected
			cursor = sty.glyphs.Cursor
		}
		b.WriteString(mainStyle.Render(cursor))
		if g.indexW > 0 {
			b.WriteString(sty.Faint.Render(padLeft(it.index, g.indexW) + " "))
		}
		if g.markerW > 0 {
			markerStyle := sty.Faint
			if it.current {
				markerStyle = sty.Accent2
			}
			b.WriteString(markerStyle.Render(padRight(it.marker, g.markerW) + " "))
		}
		b.WriteString(mainStyle.Render(padRight(ansi.Truncate(it.primary, g.nameW, "…"), g.nameW)))
		if g.artistW > 0 {
			b.WriteString("   " + sty.Muted.Render(padRight(ansi.Truncate(it.secondary, g.artistW, "…"), g.artistW)))
		}
		if g.rightW > 0 {
			b.WriteString("   " + sty.Faint.Render(padLeft(it.right, g.rightW)))
		}
	}
	return b.String()
}

// renderTitledList 渲染带标题行的列表块并钳制到 height 行：
// 「▍ 名称  附注」与列表块左缘对齐（列表块居中时一并缩进）。
func renderTitledList(title, note string, l listView, sty styles, width, height int) string {
	head := sty.Accent2.Render("▍ ") + sty.Title.Render(title)
	if note != "" {
		head += sty.Faint.Render("  " + note)
	}
	if ind := listIndent(l, sty, width); ind > 0 {
		head = strings.Repeat(" ", ind) + head
	}
	return fixHeight(lipgloss.JoinVertical(lipgloss.Left, head, "", renderList(l, sty, width)), height)
}
