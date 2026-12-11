// 渲染层：唯一允许使用 lipgloss 的地方（theme.go 与各 *_view.go）。
// 交互层在 View 前先把 Model 收敛为 viewState 纯数据快照，渲染函数只消费
// 快照与 styles，不接触 netease/queue 等内部类型。
//
// 本文件只画界面框架：头部、分隔线、正文区分发、歌词区、播放信息块（音符舞台、歌名行、进度线）、帮助行。
// 各界面与控件的渲染在各自的 *_view.go：列表（list_view）、二级菜单（songs_view）、
// 登录页（login_view）、弹窗（popups_view）、封面与终端图片（cover_view）。
//
// 视觉语言：纯字符栅格。头部品牌行 + 整宽细分隔线确立秩序；列表为
// 对齐的等宽列（标记 / 主文本 / 次文本 / 右列）；明暗三级（faint <
// muted < foreground）承担层次，双强调色小剂量点缀；弹窗以主题边框
// 居中浮于纯黑背景之上。

package ui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// chromeFixed 是正文区之外固定占用的行数：
// 头部(1) + 分隔线(1) + 空行(1) + 音符舞台(1) + 歌名行(1) + 进度线(1) + 帮助(1)。
// 歌词区行数与各区块间距（来自配置）另计。
// 交互层按同一常量计算列表高度。
const chromeFixed = 7

type bodyKind int

const (
	bodyList   bodyKind = iota // 列表正文（一级菜单）
	bodyNotice                 // 加载/错误等提示
	bodyLogin                  // 登录页（二维码）
	bodySongs                  // 二级菜单：左封面/歌词，右歌单列表
)

// bodyView 正文区快照。
type bodyView struct {
	kind   bodyKind
	notice string
	isErr  bool
	note   string    // bodyList：列表上方的一行提示（如在线歌单不可用的原因）
	list   listView  // bodyList
	login  loginView // bodyLogin
	songs  songsView // bodySongs
}

// statusView 状态栏快照：只保留正在播放的核心信息，
// 音质/模式/音量等次要信息移到头部右侧弱化显示。
type statusView struct {
	err      string // 非空时整行替换
	playing  bool
	paused   bool
	frame    int     // 音符动画的帧序号（播放中推进）
	elapsed  float64 // 已播放秒数
	duration float64 // 总时长秒数，0 表示未知
	track    string  // "歌名 - 艺术家"（可能处于逐字出现中，仅含已出现部分）
	pos      int     // 歌单内位置（从 1 计），0 表示不在歌单
	total    int
	nextUp   int    // 待播数量
	netRetry bool   // 播放失败等待网络自动重试中
	loading  bool   // 播放地址拉取中（无音频出声，位置冻结）
	note     string // 一次性提示
	noteErr  bool   // note 按错误样式展示
}

// progressView 播放进度快照。
type progressView struct {
	pos float64 // 已播放秒数
	dur float64 // 总时长秒数
	ok  bool    // 是否可显示（播放中且时长已知）
}

// viewState 一帧界面的纯数据快照。
type viewState struct {
	width  int
	height int

	headerRight string // 头部右侧的次要信息（模式 · 音质 · 音量）

	body        bodyView
	embedsCover bool // 当前页面在正文内画封面与歌词：外层歌词区收起，正文占满

	lyrics           []string // 歌词原文（未截断）
	lyricCur         int      // 当前歌词行下标，-1 表示尚未到第一句
	lyricLines       int      // 歌词显示总行数
	gapAbove         int      // 歌词区与正文区之间的空行数
	gapBelow         int      // 歌词区与歌曲信息之间的空行数
	playbackGapBelow int      // 播放信息块与操作帮助行之间的空行数

	progress progressView
	status   statusView

	popup popupSnapshot // 打开中的弹窗快照，nil 表示无；renderRoot 直接调其 render

	helpBindings []key.Binding
}

// renderRoot 渲染整屏内容；弹窗打开时正文被弹窗替换，弹窗居中于帮助行以上的区域——
// 底部帮助行在任何状态下都是同一行。窗口高度未知（为 0）时弹窗至少占一行。
func renderRoot(s viewState, sty styles) string {
	if s.popup != nil {
		return s.popup.render(sty, s.width, max(1, s.height-1)) + "\n" + renderHint(s.helpBindings, s.width, sty)
	}
	return renderContent(s, sty)
}

func renderContent(s viewState, sty styles) string {

	lyricHeight, gapAbove := s.lyricLines, s.gapAbove
	if s.embedsCover {
		lyricHeight, gapAbove = 0, 0
	}
	bodyH := max(1, s.height-chromeFixed-lyricHeight-gapAbove-s.gapBelow-s.playbackGapBelow)
	blocks := []string{
		renderHeader(s.width, s.headerRight, sty),
		renderRule(s.width, sty),
		"",
		renderBody(s, sty, bodyH),
	}
	for range gapAbove {
		blocks = append(blocks, "")
	}
	if !s.embedsCover {
		blocks = append(blocks, renderLyrics(s.lyrics, s.lyricCur, s.lyricLines, s.width, sty))
	}
	for range s.gapBelow {
		blocks = append(blocks, "")
	}
	// 播放信息块：音符舞台行在上（跳起的音符），歌名行在下（右侧带时间），进度线像它的下划线；
	// 歌名行按窗口宽度截断。
	blocks = append(blocks,
		renderStage(s.status, sty),
		ansi.Truncate(renderStatus(s.status, s.width, sty), max(1, s.width), ""),
		renderProgress(s.progress, s.width, sty),
	)
	for range s.playbackGapBelow {
		blocks = append(blocks, "")
	}
	// 帮助行单独拼接：它按设计不随宽度裁剪，也不参与正文块的对齐补白。
	return lipgloss.JoinVertical(lipgloss.Left, blocks...) + "\n" + renderHint(s.helpBindings, s.width, sty)
}

// fixHeight 将内容钳制为固定行数：超出截断，不足补空行。
func fixHeight(content string, lines int) string {
	ls := strings.Split(content, "\n")
	if len(ls) > lines {
		ls = ls[:lines]
	}
	for len(ls) < lines {
		ls = append(ls, "")
	}
	return strings.Join(ls, "\n")
}

// padHeight 只将内容补足到固定行数，不截断。
func padHeight(content string, lines int) string {
	ls := strings.Split(content, "\n")
	for len(ls) < lines {
		ls = append(ls, "")
	}
	return strings.Join(ls, "\n")
}

// centerLine 将单行内容水平居中于 width 宽度内。
func centerLine(s string, width int) string {
	pad := (width - ansi.StringWidth(s)) / 2
	if pad <= 0 {
		return s
	}
	return strings.Repeat(" ", pad) + s
}

// renderHeader 渲染头部：左侧品牌标记 + 名称，右侧次要信息（微光）；
// 宽度不足时舍弃右侧信息，保证品牌完整。
func renderHeader(width int, right string, sty styles) string {
	mark := sty.glyphs.HeaderMark
	left := sty.Accent2.Render(mark) + " " + sty.Title.Render("木末") + sty.Faint.Render(" molpe")
	lw := ansi.StringWidth(mark) + 1 + ansi.StringWidth("木末 molpe")
	if right == "" || width <= 0 {
		return left
	}
	gap := width - lw - ansi.StringWidth(right)
	if gap < 2 {
		return left
	}
	return left + strings.Repeat(" ", gap) + sty.Faint.Render(right)
}

// renderRule 渲染头部下方的整宽细分隔线（微光）。
func renderRule(width int, sty styles) string {
	if width <= 0 || sty.glyphs.Rule == "" {
		return ""
	}
	return sty.Faint.Render(strings.Repeat(sty.glyphs.Rule, width))
}

// renderBody 渲染正文区并钳制到固定行数；提示类内容在区域内居中，
// 登录页二维码只补不截（截断将无法扫描）。
func renderBody(s viewState, sty styles, bodyH int) string {
	switch b := s.body; b.kind {
	case bodyLogin:
		return padHeight(renderLogin(b.login, sty, s.width), bodyH)
	case bodyNotice:
		notice := sty.Faint.Render(b.notice)
		if b.isErr {
			notice = sty.Error.Render(b.notice)
		}
		return fixHeight(centerLine(notice, s.width), bodyH)
	case bodySongs:
		return renderSongs(s, b.songs, sty, bodyH)
	default:
		body := renderList(b.list, sty, s.width)
		if b.note != "" {
			note := sty.Faint.Render(b.note)
			if b.isErr {
				note = sty.Error.Render(b.note)
			}
			body = note + "\n" + body
		}
		return fixHeight(body, bodyH)
	}
}

// renderStage 渲染音符舞台行：跳到上面的音符画在歌名行指示区的正上方，其余为空；
// 无播放或错误提示接管歌名行时整行留空。
func renderStage(st statusView, sty styles) string {
	if st.err != "" || !st.playing {
		return ""
	}
	stage, _ := statusRows(st, sty)
	if stage == "" {
		return ""
	}
	return " " + stage
}

// renderStatus 渲染歌名行：左侧是落下的音符与曲名（暂停 / 加载中弱化），其后依次是歌单内位置、
// 状态（等待网络 / 加载中）、待播数与一次性提示；右侧右对齐「已播 / 总长」时间，曲名侧过宽时
// 截断给时间让位。仅错误提示会整行替换。
func renderStatus(st statusView, width int, sty styles) string {
	if st.err != "" {
		return sty.Error.Render("✗ " + st.err)
	}
	if !st.playing {
		return sty.Faint.Render("♪ 未在播放")
	}
	trackStyle := sty.Title
	if st.paused || st.loading {
		trackStyle = sty.Muted
	}
	_, icon := statusRows(st, sty)
	status := " " + icon + "  " + trackStyle.Render(st.track)
	if st.pos > 0 {
		status += sty.Faint.Render(fmt.Sprintf("  %d/%d", st.pos, st.total))
	}
	if st.netRetry {
		status += sty.Accent2.Render("  ·  等待网络")
	} else if st.loading {
		status += sty.Muted.Render("  ·  加载中")
	}
	if st.nextUp > 0 {
		status += sty.Faint.Render(fmt.Sprintf("  待播 %d", st.nextUp))
	}
	if st.note != "" {
		noteStyle := sty.Faint
		if st.noteErr {
			noteStyle = sty.Error
		}
		status += noteStyle.Render("  ·  " + st.note)
	}
	if st.duration > 0 && width > 0 {
		right := sty.Faint.Render(formatTime(st.elapsed) + " / " + formatTime(st.duration))
		// 给时间留出位置与两格间隔，曲名侧过宽时截断，再把时间推到右缘。
		status = ansi.Truncate(status, width-ansi.StringWidth(right)-2, "…")
		status += padLeft(right, width-ansi.StringWidth(status))
	}
	return status
}

// statusRows 播放指示的两排内容：主题 notes 里的每个音符占固定一列，在舞台行（up）与歌名行（down）
// 之间交替跳起，相邻音符错开相位、跳起的一组逐拍轮转，整体像波浪；每两拍换一次位置。
// 暂停 / 加载中 / 等待网络时全部落在歌名行静止。主题未配置音符时静态显示 Playing 符号于歌名行，
// 舞台行留空。指示区与屏幕边缘、曲名之间各留空格（由调用处补），不贴边。
func statusRows(st statusView, sty styles) (up, down string) {
	notes := []rune(sty.glyphs.Notes)
	if len(notes) == 0 {
		return "", sty.Accent2.Render(strings.TrimRight(sty.glyphs.Playing, " "))
	}
	if len(notes) == 1 || st.paused || st.loading {
		return "", sty.Accent2.Render(string(notes))
	}
	n := len(notes)
	var u, d strings.Builder
	for i, r := range notes {
		if (st.frame/2+i)%n < n/2 {
			u.WriteRune(r)
			d.WriteByte(' ')
		} else {
			u.WriteByte(' ')
			d.WriteRune(r)
		}
	}
	return sty.Accent2.Render(u.String()), sty.Accent2.Render(d.String())
}

// renderProgress 渲染进度线：整宽细线，已播部分主强调色、末端一格播放头副强调色，
// 其余微光；无播放或时长未知时整行留空（保持栅格稳定）。
func renderProgress(p progressView, width int, sty styles) string {
	if !p.ok || p.dur <= 0 || width <= 0 {
		return ""
	}
	pos := min(p.pos, p.dur)
	filled := min(int(pos/p.dur*float64(width)), width)
	var bar string
	if filled > 0 {
		head := sty.glyphs.ProgressHead
		if head == "" {
			head = sty.glyphs.ProgressFill
		}
		if ansi.StringWidth(head) == 1 {
			bar = sty.Accent.Render(strings.Repeat(sty.glyphs.ProgressFill, filled-1)) + sty.Accent2.Render(head)
		} else {
			bar = sty.Accent.Render(strings.Repeat(sty.glyphs.ProgressFill, filled))
		}
	}
	return bar + sty.Faint.Render(strings.Repeat(sty.glyphs.ProgressEmpty, width-filled))
}

func formatTime(sec float64) string {
	s := max(0, int(sec))
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// renderLyrics 渲染滚动歌词区：固定 n 行，当前句居中并以主强调色高亮，
// 其余句按与当前句的距离从前景色平滑渐变到微光色（逐行取档，档位随
// 歌词行数自适应）；开头结尾不足时留空；无歌词时整区留空。第一句尚未
// 开始时按第一句居中排版但不高亮，避免整区位置跳变。歌词文本水平居中于窗口。
func renderLyrics(lines []string, cur, n, width int, sty styles) string {
	center := n / 2
	anchor := max(0, cur)
	maxD := max(center, n-1-center)
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		idx := i - center + anchor
		if idx < 0 || idx >= len(lines) {
			out = append(out, "")
			continue
		}
		text := lines[idx]
		if width > 0 {
			text = ansi.Truncate(text, width, "")
		}

		if pad := (width - ansi.StringWidth(text)) / 2; pad > 0 {
			text = strings.Repeat(" ", pad) + text
		}
		if idx == cur {
			out = append(out, sty.Selected.Render(text))
			continue
		}
		d := idx - anchor
		if d < 0 {
			d = -d
		}
		out = append(out, lyricStyle(sty, d, maxD).Render(text))
	}
	return strings.Join(out, "\n")
}

// lyricStyle 按与当前句的距离 d（>=0）返回渐变样式：相邻句接近前景色，
// 最远端（d == maxD）落在微光色上；渐变不可用（主题色无法解析）时
// 回退为前景/微光两档。
func lyricStyle(sty styles, d, maxD int) lipgloss.Style {
	if d <= 0 || maxD <= 1 || len(sty.lyricRamp) == 0 {
		if d <= 1 {
			return sty.Item
		}
		return sty.Faint
	}
	return sty.lyricRamp[(d-1)*(len(sty.lyricRamp)-1)/(maxD-1)]
}

// renderHint 渲染底部帮助行：按键名用副强调色、说明用微光色，整行右对齐到 width 列。
// 内容由壳层固定给出，不按宽度裁剪——过宽由终端自行处理。
func renderHint(bindings []key.Binding, width int, sty styles) string {
	parts := make([]string, 0, len(bindings))
	for _, b := range bindings {
		h := b.Help()
		parts = append(parts, sty.Accent2.Render(h.Key)+" "+sty.Faint.Render(h.Desc))
	}
	return padLeft(strings.Join(parts, "  "), width)
}
