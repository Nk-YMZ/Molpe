// 登录页的渲染：二维码装框居中，下方为带动画帧的状态行。

package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

type loginView struct {
	art    string // 二维码字符画
	status string
	notice string
	frame  int // 状态行动画帧序号
}

// loginFrames 登录页状态行的块状旋转帧。
var loginFrames = []string{"▖", "▘", "▝", "▗"}

// renderLogin 渲染登录页：二维码装框居中，下方为带动画帧的状态行。
func renderLogin(l loginView, sty styles, width int) string {
	var blocks []string
	if l.notice != "" {
		blocks = append(blocks, centerLine(sty.Muted.Render(l.notice), width), "")
	}
	if l.art != "" {
		box := lipgloss.NewStyle().Padding(0, 1)
		if !sty.noBorder {
			box = box.Border(sty.border).BorderForeground(sty.borderColor)
		}
		for _, line := range strings.Split(box.Render(l.art), "\n") {
			blocks = append(blocks, centerLine(line, width))
		}
		blocks = append(blocks, "")
	}
	status := l.status
	if l.art != "" && status != "" {
		frame := loginFrames[l.frame%len(loginFrames)]
		status = sty.Accent2.Render(frame) + " " + sty.Muted.Render(status)
	} else if status != "" {
		status = sty.Muted.Render(status)
	}
	blocks = append(blocks, centerLine(status, width))
	return strings.Join(blocks, "\n")
}
