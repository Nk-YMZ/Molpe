// 快捷键说明弹窗的渲染：每个分组一栏横向排布。栏首是「分组名 + 下划线填满栏宽」的表头，
// 其下每行是「键名  说明」两列：键名列按栏内最宽的键对齐，栏宽按栏内最宽的行对齐；
// 各栏共用滚动窗口，窗口外的行不画。

package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// helpGroupGap 栏间距（空格数）。
const helpGroupGap = 4

// helpView 快捷键弹窗快照：各栏内容与滚动窗口。
type helpView struct {
	groups []helpGroup
	offset int
	height int
}

func (v helpView) render(sty styles, width, height int) string {
	// 每栏先排成文本行并测出栏宽。
	cols := make([][]string, len(v.groups))
	colW := make([]int, len(v.groups))
	rows, inner := 0, 0
	for c, g := range v.groups {
		keyW := 0
		for _, b := range g.keys {
			keyW = max(keyW, ansi.StringWidth(b.Help().Key))
		}
		colW[c] = ansi.StringWidth(g.name)
		cols[c] = []string{sty.Muted.Render(g.name)}
		for _, b := range g.keys {
			h := b.Help()
			cols[c] = append(cols[c], sty.Accent2.Render(padRight(h.Key, keyW))+" "+sty.Item.Render(h.Desc))
			colW[c] = max(colW[c], keyW+1+ansi.StringWidth(h.Desc))
		}
		// 表头：分组名后以下划线填满栏宽。
		cols[c][0] += sty.Faint.Render(strings.Repeat(sty.glyphs.Rule, colW[c]-ansi.StringWidth(g.name)))
		rows = max(rows, len(cols[c]))
		inner += colW[c]
	}
	inner += helpGroupGap * max(0, len(cols)-1)

	// 按滚动窗口逐行横向拼接；某栏没有这一行时留等宽空白。
	end := min(v.offset+v.height, rows)
	body := make([]string, 0, end-v.offset)
	for i := v.offset; i < end; i++ {
		cells := make([]string, len(cols))
		for c := range cols {
			if i < len(cols[c]) {
				cells[c] = padRight(cols[c][i], colW[c])
			} else {
				cells[c] = strings.Repeat(" ", colW[c])
			}
		}
		body = append(body, strings.TrimRight(strings.Join(cells, strings.Repeat(" ", helpGroupGap)), " "))
	}
	return popupFrame("快捷键", inner, body, sty, width, height)
}
