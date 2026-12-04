// 二级菜单（歌单内歌曲）的渲染：宽窗口左栏封面/曲名/歌词、右栏歌单列表，
// 窄窗口歌词在上、列表在下。

package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// songsView 二级菜单正文快照：右栏为歌单列表，左栏为在播曲目的封面与歌词。
type songsView struct {
	title, titleNote string          // 右栏标题：歌单名与曲目数
	list             listView        // 歌单内歌曲，在播曲目带标记
	nowPlaying       *nowPlayingView // 左栏：封面与曲目信息；没有在播曲目时为 nil
}

// nowPlayingView 左栏的封面与曲目信息。
type nowPlayingView struct {
	art                  string // 封面：色块字符画或终端图片占位符，空时显示 coverStatus
	coverStatus          string // 封面不可用时的说明（可多行）
	title, artist, album string
}

// songsGeometry 二级菜单的几何参数。宽窗口为左右双栏：左栏封面 + 曲目信息 + 歌词，
// 右栏歌单列表；coverWidth 为 0 表示窄窗口，歌词在上、列表在下，不显示封面。
type songsGeometry struct {
	coverWidth, coverHeight int
	leftWidth, listWidth    int
	lyricHeight, listHeight int
}

func songsLayout(width, height, lyricLines int) songsGeometry {
	w := max(1, min(200, width-4))
	if width < 58 || height < 16 {
		lyrics := max(1, min(lyricLines, height-5))

		return songsGeometry{
			leftWidth: max(1, width), listWidth: max(1, width),
			lyricHeight: lyrics, listHeight: max(1, height-lyrics-3),
		}
	}

	lyrics := max(1, min(lyricLines, height-10))
	leftWidth := min(96, (w-6)/2)
	coverWidth := min(leftWidth, (height-lyrics-6)*2)
	coverWidth -= coverWidth % 2
	return songsGeometry{
		coverWidth: coverWidth, coverHeight: coverWidth / 2,
		leftWidth: leftWidth, listWidth: w - leftWidth - 6,
		lyricHeight: lyrics, listHeight: max(1, height-2),
	}
}

// renderSongs 渲染二级菜单：左栏（封面、曲名/艺术家/专辑、歌词）与右栏歌单列表
// 双栏并排、整体在正文区居中；窄窗口改为歌词在上、列表在下。
func renderSongs(s viewState, v songsView, sty styles, height int) string {
	layout := songsLayout(s.width, height, s.lyricLines)
	lyrics := renderLyrics(s.lyrics, s.lyricCur, layout.lyricHeight, layout.leftWidth, sty)
	if v.nowPlaying == nil {
		lyrics = "" // 没有在播曲目：左栏封面位已有「未在播放」说明，歌词区不再重复提示
	} else if len(s.lyrics) == 0 {
		lyrics = centerLine(sty.Muted.Render("暂无歌词"), layout.leftWidth)
	}
	lyrics = fixHeight(lyrics, layout.lyricHeight)
	list := renderTitledList(v.title, v.titleNote, v.list, sty, layout.listWidth, layout.listHeight+2)
	if layout.coverWidth == 0 {
		return fixHeight(strings.Join([]string{lyrics, "", list}, "\n"), height)
	}
	left := padHeight(renderNowPlaying(v.nowPlaying, lyrics, layout, sty), height)
	row := lipgloss.JoinHorizontal(lipgloss.Top, left, "      ", list)
	return fixHeight(lipgloss.Place(s.width, height, lipgloss.Center, lipgloss.Center, row), height)
}

// renderNowPlaying 渲染左栏：封面（或终端图片占位符，均无时居中显示说明文字）、
// 居中的曲名/艺术家/专辑，其下是歌词。没有在播曲目时只在封面位显示「未在播放」。
func renderNowPlaying(np *nowPlayingView, lyrics string, layout songsGeometry, sty styles) string {
	if np == nil {
		np = &nowPlayingView{coverStatus: "未在播放"}
	}
	art := np.art
	if art == "" {
		art = lipgloss.Place(layout.coverWidth, layout.coverHeight, lipgloss.Center, lipgloss.Center,
			sty.Faint.Render(ansi.Hardwrap(np.coverStatus, layout.coverWidth, true)))
	}
	art = lipgloss.PlaceHorizontal(layout.leftWidth, lipgloss.Center, art)
	text := func(value string, style lipgloss.Style) string {
		return centerLine(style.Render(ansi.Truncate(value, max(1, layout.leftWidth), "")), layout.leftWidth)
	}
	return strings.Join([]string{art, "", text(np.title, sty.Title), text(np.artist, sty.Muted), text(np.album, sty.Faint), "", lyrics}, "\n")
}
