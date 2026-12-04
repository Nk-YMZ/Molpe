// 渲染层：唯一允许使用 lipgloss 的地方（theme.go 与各 *_view.go）。
// 交互层在 View 前先把 Model 收敛为 viewState 纯数据快照，渲染函数只消费
// 快照与 styles，不接触 netease/queue 等内部类型。
//
// 本文件只画界面框架：头部、分隔线、正文区分发、歌词区、进度条、状态栏、帮助行。
// 各界面与控件的渲染在各自的 *_view.go：列表（list_view）、二级菜单（songs_view）、
// 登录页（login_view）、弹窗（popups_view）、封面与终端图片（cover_view）。
//
// 视觉语言：纯字符栅格。头部品牌行 + 整宽细分隔线确立秩序；列表为
// 对齐的等宽列（标记 / 主文本 / 次文本 / 右列）；明暗三级（faint <
// muted < foreground）承担层次，双强调色小剂量点缀；弹窗以字符
// 阴影浮于纯黑背景之上。

package ui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// chromeFixed 是正文区之外固定占用的行数：
// 头部(1) + 分隔线(1) + 空行(1) + 进度(1) + 状态(1) + 帮助(1)。
// 歌词区行数与各区块间距（来自配置）另计。
// 交互层按同一常量计算列表高度。
const chromeFixed = 6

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
	track    string // "歌名 - 艺术家"（可能处于逐字出现中，仅含已出现部分）
	pos      int    // 歌单内位置（从 1 计），0 表示不在歌单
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
	gapBelow         int      // 歌词区与进度条之间的空行数
	playbackGapBelow int      // 播放信息块与操作帮助行之间的空行数

	progress progressView
	status   statusView

	popup   *popupView         // 队列弹窗，nil 表示关闭
	picker  *listView          // 主题选择弹窗，nil 表示关闭
	quality *qualityPickerView // 音质选择弹窗，nil 表示关闭

	helpBindings []key.Binding
}

// renderRoot 渲染整屏内容；弹窗打开时正文被弹窗替换。
func renderRoot(s viewState, sty styles) string {
	content := renderContent(s, sty)
	switch {
	case s.quality != nil:
		content = renderQualityPicker(*s.quality, sty, s.width, s.height)
	case s.popup != nil:
		content = renderQueuePopup(*s.popup, sty, s.width, s.height)
	case s.picker != nil:
		content = renderThemePicker(*s.picker, sty, s.width, s.height)
	}
	return content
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
	blocks = append(blocks,
		renderProgress(s.progress, s.width, sty),

		ansi.Truncate(renderStatus(s.status, sty), max(1, s.width), ""),
	)
	for range s.playbackGapBelow {
		blocks = append(blocks, "")
	}
	blocks = append(blocks, renderHint(s.helpBindings, s.width, sty))
	return lipgloss.JoinVertical(lipgloss.Left, blocks...)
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
		return fixHeight(renderList(b.list, sty, s.width), bodyH)
	}
}

// renderStatus 渲染状态栏：常驻正在播放的核心信息，操作提示追加其后；
// 仅错误提示会整行替换。
func renderStatus(st statusView, sty styles) string {
	if st.err != "" {
		return sty.Error.Render("✗ " + st.err)
	}
	if !st.playing {
		return sty.Faint.Render("♪ 未在播放")
	}
	icon := sty.glyphs.Playing
	if st.paused || st.loading {
		icon = sty.glyphs.Paused
	}
	trackStyle := sty.Title
	if st.paused || st.loading {
		trackStyle = sty.Muted
	}
	status := sty.Accent2.Render(icon) + trackStyle.Render(st.track)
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
	return status
}

// renderProgress 渲染播放进度条：像素块状填充 + 热端 + 微光空余部分，
// 两端为时间标签；无播放或时长未知时整行留空（保持栅格稳定）。
func renderProgress(p progressView, width int, sty styles) string {
	if !p.ok || p.dur <= 0 {
		return ""
	}
	pos := min(p.pos, p.dur)
	left, right := formatTime(pos), formatTime(p.dur)
	barW := width - 14
	if barW < 8 {
		return sty.Faint.Render(left + " / " + right)
	}
	filled := min(int(pos/p.dur*float64(barW)), barW)
	var bar string
	if filled > 0 {
		fill := strings.Repeat(sty.glyphs.ProgressFill, filled)

		head := sty.glyphs.ProgressHead
		if head == "" {
			head = sty.glyphs.ProgressFill
		}
		if ansi.StringWidth(head) == 1 && filled >= 1 {
			bar = sty.Accent.Render(strings.Repeat(sty.glyphs.ProgressFill, filled-1)) + sty.Accent2.Render(head)
		} else {
			bar = sty.Accent.Render(fill)
		}
	}
	bar += sty.Faint.Render(strings.Repeat(sty.glyphs.ProgressEmpty, barW-filled))
	return sty.Faint.Render(left) + " " + bar + " " + sty.Faint.Render(right)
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

// renderHint 渲染底部帮助行：按键名用副强调色、说明用微光色，
// 宽度不足时从尾部舍弃条目，保证不换行。
func renderHint(bindings []key.Binding, width int, sty styles) string {
	var parts []string
	used := 0
	for _, b := range bindings {
		h := b.Help()
		if h.Key == "" || h.Desc == "" {
			continue
		}
		w := ansi.StringWidth(h.Key) + 1 + ansi.StringWidth(h.Desc)
		if used > 0 {
			w += 2
		}
		if width > 0 && used+w > width {
			break
		}
		parts = append(parts, sty.Accent2.Render(h.Key)+" "+sty.Faint.Render(h.Desc))
		used += w
	}
	return strings.Join(parts, "  ")
}
