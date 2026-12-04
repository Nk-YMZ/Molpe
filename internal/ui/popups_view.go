// 弹窗的渲染：各快照类型实现 render（见 popup.go 的 popupSnapshot），壳的 renderRoot
// 只调 render、不区分是哪个弹窗；公共外框（标题、分隔线、边框、阴影、居中）由 popupFrame
// 统一完成。列表类弹窗（主题、音质）共用 listPopupView。

package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// popupFrame 弹窗的公共外框：标题、分隔线、正文各行与底部提示行，装入主题边框、
// 附字符阴影后居中放置在 width×height 的区域内；inner 为内容宽度（分隔线长度）。
// body 与 footer 是已按主题着色的文本行。
func popupFrame(title string, inner int, body []string, footer string, sty styles, width, height int) string {
	lines := []string{
		sty.Accent2.Bold(true).Render(ansi.Truncate(title, inner, "")),
		sty.Faint.Render(strings.Repeat(sty.glyphs.Rule, inner)),
	}
	lines = append(lines, body...)
	if footer != "" {
		lines = append(lines, footer)
	}
	return placeCentered(lipgloss.JoinVertical(lipgloss.Left, lines...), sty, width, height)
}

// pickerFooter 列表类弹窗共用的底部按键提示：键名副强调色、说明微光。
func pickerFooter(sty styles) string {
	return sty.Accent2.Render("enter") + sty.Faint.Render(" 应用  ") + sty.Accent2.Render("esc") + sty.Faint.Render(" 关闭")
}

// ---- 播放队列 ----

// queueRowView 队列弹窗的一行快照。
type queueRowView struct {
	header  bool   // 分区标题行
	title   string // header 行文本
	text    string // 曲目行文本
	current bool   // 当前播放曲目（加播放符号）
	dim     bool   // 历史/后续（弱化显示）
}

// queuePopupView 队列弹窗快照：全部行与滚动窗口。
type queuePopupView struct {
	rows   []queueRowView
	cursor int
	offset int
	height int
}

// render 渲染播放队列：分区标题两侧缀装饰线并与其上内容空一行，曲目行按来源弱化，
// 当前曲目带播放符号，光标行加光标符号；窗口外的行不画。
func (v queuePopupView) render(sty styles, width, height int) string {
	body := make([]string, 0, v.height)
	if len(v.rows) == 0 {
		body = append(body, sty.Faint.Render("（空）"))
	}
	end := min(v.offset+v.height, len(v.rows))
	for i := v.offset; i < end; i++ {
		row := v.rows[i]
		if row.header {
			if i > v.offset {
				body = append(body, "")
			}
			body = append(body, sty.Faint.Render(sty.popupRule+" ")+sty.Muted.Render(row.title)+sty.Faint.Render(" "+sty.popupRule))
			continue
		}
		text := ansi.Truncate(row.text, queuePopupWidth-4, "")
		marker, style := sty.cursorBlank, sty.Item
		switch {
		case row.current:
			marker, style = sty.glyphs.Playing, sty.Selected
		case row.dim:
			style = sty.Faint
		}
		if i == v.cursor {
			if !row.current {
				marker = sty.glyphs.Cursor
			}
			style = sty.Selected
		}
		body = append(body, style.Render(marker+text))
	}
	footer := sty.Accent2.Render("j/k") + sty.Faint.Render(" 移动  ") +
		sty.Accent2.Render("del") + sty.Faint.Render(" 删除  ") + sty.Accent2.Render("esc") + sty.Faint.Render(" 关闭")
	return popupFrame("播放队列", queuePopupWidth-4, body, footer, sty, width, height)
}

// ---- 列表类弹窗（主题选择、音质选择）----

// listPopupView 列表类弹窗快照：标题、列表与列表下方的说明行。
type listPopupView struct {
	title    string
	maxInner int // 内容宽度上限；实际宽度随窗口收窄
	list     listView
	notes    []string // 列表下方的说明行（次要文本色），可为空字符串占位
	hint     string   // 说明行之后的一句补充提示（微光），可为空
}

// render 渲染列表类弹窗：标题、分隔线、列表、空行、说明行、补充提示与底部按键提示。
func (v listPopupView) render(sty styles, width, height int) string {
	inner := max(1, min(v.maxInner, width-8))
	body := []string{renderList(v.list, sty, inner), ""}
	for _, n := range v.notes {
		body = append(body, sty.Muted.Render(ansi.Truncate(n, inner, "")))
	}
	if v.hint != "" {
		body = append(body, sty.Faint.Render(ansi.Truncate(v.hint, inner, "")))
	}
	return popupFrame(v.title, inner, body, pickerFooter(sty), sty, width, height)
}

// placeCentered 将内容装入主题边框，附字符阴影后居中放置在屏幕上。
func placeCentered(content string, sty styles, width, height int) string {
	box := lipgloss.NewStyle().Padding(0, 2)
	if !sty.noBorder {
		box = box.Border(sty.border).BorderForeground(sty.borderColor)
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, addShadow(box.Render(content), sty, width, height))
}

// addShadow 在内容块的右侧与底部各加一格微光字符阴影（░），
// 在纯黑背景上形成浮起的空间感；空间不足时放弃阴影。
func addShadow(s string, sty styles, width, height int) string {
	lines := strings.Split(s, "\n")
	w := 0
	for _, l := range lines {
		w = max(w, ansi.StringWidth(l))
	}
	if w == 0 || w+2 > width || len(lines)+1 > height {
		return s
	}
	shadow := sty.Faint.Render("░")
	for i, l := range lines {
		lines[i] = l + strings.Repeat(" ", w-ansi.StringWidth(l)) + shadow
	}
	bottom := strings.Repeat(" ", 2) + sty.Faint.Render(strings.Repeat("░", max(0, w-1)))
	return strings.Join(append(lines, bottom), "\n")
}
