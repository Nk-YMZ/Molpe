// 快捷键说明弹窗的渲染：分组标题两侧缀装饰线（与队列弹窗一致），
// 条目为「键名  说明」两列，键名列按全部条目的最大宽度对齐。

package ui

import (
	"github.com/charmbracelet/x/ansi"
)

// helpRow 弹窗的一行：分组标题（group）、按键条目（keys、desc）或两者皆空的空行。
type helpRow struct {
	group string
	keys  string
	desc  string
}

// helpView 快捷键弹窗快照：全部行与滚动窗口，渲染时只画窗口内的行。
type helpView struct {
	rows   []helpRow
	offset int
	height int
}

func (v helpView) render(sty styles, width, height int) string {
	keyW := 0
	for _, r := range v.rows {
		if r.group == "" {
			keyW = max(keyW, ansi.StringWidth(r.keys))
		}
	}
	end := min(v.offset+v.height, len(v.rows))
	body := make([]string, 0, v.height)
	for _, r := range v.rows[v.offset:end] {
		switch {
		case r.group != "":
			body = append(body, sty.Faint.Render(sty.popupRule+" ")+sty.Muted.Render(r.group)+sty.Faint.Render(" "+sty.popupRule))
		case r.keys != "":
			body = append(body, sty.Accent2.Render(padRight(r.keys, keyW))+" "+sty.Item.Render(r.desc))
		default:
			body = append(body, "")
		}
	}
	return popupFrame("快捷键", helpWidth-4, body, sty, width, height)
}
