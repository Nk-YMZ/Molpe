// 弹窗的渲染：播放队列、主题选择、音质选择，统一装框、附字符阴影并居中于整屏。

package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// popupRowView 队列弹窗行快照。
type popupRowView struct {
	header  bool   // 分区标题行
	title   string // header 行文本
	text    string // 曲目行文本
	current bool   // 当前播放曲目（加播放符号）
	dim     bool   // 历史/后续（弱化显示）
}

// popupView 队列弹窗快照。
type popupView struct {
	rows   []popupRowView
	cursor int
	offset int
	height int
}

type qualityPickerView struct {
	list    listView
	actual  string
	details string
}

// renderQueuePopup 渲染播放队列弹窗，带字符阴影居中放置在整个屏幕上。
func renderQueuePopup(p popupView, sty styles, width, height int) string {
	var b strings.Builder
	b.WriteString(sty.Accent2.Bold(true).Render("播放队列") + "\n")
	b.WriteString(sty.Faint.Render(strings.Repeat(sty.glyphs.Rule, queuePopupWidth-4)) + "\n")
	if len(p.rows) == 0 {
		b.WriteString(sty.Faint.Render("（空）") + "\n")
	}
	end := min(p.offset+p.height, len(p.rows))
	for i := p.offset; i < end; i++ {
		row := p.rows[i]
		if row.header {

			if i > p.offset {
				b.WriteString("\n")
			}
			b.WriteString(sty.Faint.Render(sty.popupRule+" ") + sty.Muted.Render(row.title) + sty.Faint.Render(" "+sty.popupRule) + "\n")
			continue
		}
		text := ansi.Truncate(row.text, queuePopupWidth-4, "")
		marker := sty.cursorBlank
		style := sty.Item
		switch {
		case row.current:
			marker = sty.glyphs.Playing
			style = sty.Selected
		case row.dim:
			style = sty.Faint
		}
		if i == p.cursor {
			if !row.current {
				marker = sty.glyphs.Cursor
			}
			style = sty.Selected
		}
		b.WriteString(style.Render(marker+text) + "\n")
	}
	b.WriteString(sty.Accent2.Render("j/k") + sty.Faint.Render(" 移动  ") + sty.Accent2.Render("del") + sty.Faint.Render(" 删除  ") + sty.Accent2.Render("esc") + sty.Faint.Render(" 关闭"))
	return placeCentered(b.String(), sty, width, height)
}

// renderQualityPicker 渲染音质选择弹窗，带字符阴影居中放置在整个屏幕上。
func renderQualityPicker(p qualityPickerView, sty styles, width, height int) string {
	w := max(1, min(44, width-8))
	hint := sty.Accent2.Render("enter") + sty.Faint.Render(" 应用  ") + sty.Accent2.Render("esc") + sty.Faint.Render(" 关闭")
	content := lipgloss.JoinVertical(lipgloss.Left,
		sty.Accent2.Bold(true).Render(ansi.Truncate("选择音质", w, "")),
		sty.Faint.Render(strings.Repeat(sty.glyphs.Rule, w)),
		renderList(p.list, sty, w),
		"",
		sty.Muted.Render(ansi.Truncate(p.actual, w, "")),
		sty.Muted.Render(ansi.Truncate(p.details, w, "")),
		sty.Faint.Render(ansi.Truncate("可用音质取决于歌曲资源与账号权限", w, "")),
		ansi.Truncate(hint, w, ""),
	)
	return placeCentered(content, sty, width, height)
}

func renderThemePicker(l listView, sty styles, width, height int) string {
	content := lipgloss.JoinVertical(lipgloss.Left,
		sty.Accent2.Bold(true).Render("选择主题"),
		sty.Faint.Render(strings.Repeat(sty.glyphs.Rule, themePickerWidth-4)),
		renderList(l, sty, themePickerWidth-4),
		"",
		sty.Accent2.Render("enter")+sty.Faint.Render(" 应用  ")+sty.Accent2.Render("esc")+sty.Faint.Render(" 关闭"),
	)
	return placeCentered(content, sty, width, height)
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
