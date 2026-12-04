// 播放队列弹窗：历史记录 / 正在播放 / 下一首播放 / 歌单后续四个分区，可滚动与删除。
// 行数据由后端状态快照重建，因此实现 stateAware：每次状态推送后重建，播放停止时关闭。

package ui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
	"molpe/internal/queue"
)

// queuePopupMaxRows 弹窗可见曲目行数上限，超出时滚动显示。
const queuePopupMaxRows = 16

// queuePopupWidth 弹窗内容宽度（字符数）。
const queuePopupWidth = 56

type queueRowKind int

const (
	rowHeader   queueRowKind = iota // 区域标题行（不可选中）
	rowHistory                      // 历史记录（含“上一首”回退出的前进位置）
	rowCurrent                      // 当前播放曲目
	rowNextUp                       // 手动添加的“下一首播放”队列
	rowUpcoming                     // 歌单后续（仅顺序/列表循环模式展示）
)

// queueRow 弹窗中的一行：kind 标明来源队列，index 为该行在来源队列中的下标；
// rowHeader 行仅使用 title。
type queueRow struct {
	kind  queueRowKind
	index int
	title string
	song  netease.Song
}

// queuePopup 播放队列弹窗。布局自上而下为：历史记录（越早越靠上）、
// 当前曲目（打开时锚定在窗口中央）、“下一首播放”队列、歌单后续。
type queuePopup struct {
	popupBase
	rows   []queueRow
	cursor int // 光标所在行（rows 下标）
	offset int // 可见窗口在 rows 中的起始下标
	height int // 可见行数
}

// open 按窗口算可见高度，重建行并把光标定位到当前曲目、尽量居中显示。
func (p *queuePopup) open(m *Model) bool {
	p.height = p.visibleHeight(m.height)
	p.rebuild(m)
	p.cursor = max(0, p.currentRow())
	maxOff := max(0, len(p.rows)-p.height)
	p.offset = min(max(0, p.cursor-p.height/2), maxOff)
	return true
}

func (p *queuePopup) visibleHeight(screenHeight int) int {
	return max(5, min(queuePopupMaxRows, screenHeight-6))
}

// resize 重算可见高度并保证光标可见。
func (p *queuePopup) resize(m *Model) {
	p.height = p.visibleHeight(m.height)
	p.ensureVisible()
}

// stateApplied 后端状态推送后重建弹窗行，光标就近校正（删除后落在原位的下一行）；
// 播放停止（无当前曲目）时关闭。
func (p *queuePopup) stateApplied(m *Model, st ipc.State) {
	if st.Playing == nil {
		p.setOpen(false)
		return
	}
	p.rebuild(m)
	p.normalizeCursor(1)
	p.ensureVisible()
}

// currentRow 返回当前曲目行在 rows 中的下标，不存在时为 -1。
func (p *queuePopup) currentRow() int {
	for i, r := range p.rows {
		if r.kind == rowCurrent {
			return i
		}
	}
	return -1
}

// moveCursor 上下移动光标，自动跳过区域标题行。
func (p *queuePopup) moveCursor(delta int) {
	c := p.cursor + delta
	for c >= 0 && c < len(p.rows) && p.rows[c].kind == rowHeader {
		c += delta
	}
	if c >= 0 && c < len(p.rows) {
		p.cursor = c
		p.ensureVisible()
	}
}

// normalizeCursor 删除重建后校正光标位置：落在标题行上时按 dir 方向
// （+1 向下、-1 向上）寻找最近的曲目行，该方向没有则反向寻找。
func (p *queuePopup) normalizeCursor(dir int) {
	if len(p.rows) == 0 {
		p.cursor = 0
		return
	}
	p.cursor = min(p.cursor, len(p.rows)-1)
	if p.rows[p.cursor].kind != rowHeader {
		return
	}
	for i := p.cursor + dir; i >= 0 && i < len(p.rows); i += dir {
		if p.rows[i].kind != rowHeader {
			p.cursor = i
			return
		}
	}
	for i := p.cursor - dir; i >= 0 && i < len(p.rows); i -= dir {
		if p.rows[i].kind != rowHeader {
			p.cursor = i
			return
		}
	}
}

// ensureVisible 调整滚动窗口使光标可见。
func (p *queuePopup) ensureVisible() {
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+p.height {
		p.offset = p.cursor - p.height + 1
	}
	if maxOff := len(p.rows) - p.height; maxOff >= 0 && p.offset > maxOff {
		p.offset = maxOff
	}
}

// rebuild 从服务端状态快照重建弹窗行，按区域分节：历史记录 /
// 正在播放 / 下一首播放 / 歌单后续。空区域不显示标题。
func (p *queuePopup) rebuild(m *Model) {
	p.rows = p.rows[:0]
	header := func(title string) {
		p.rows = append(p.rows, queueRow{kind: rowHeader, title: title})
	}
	q := m.st.Queue
	hist := q.History
	hpos := q.Hpos
	// 历史记录：按时间正序，越早越靠上。
	if hpos > 0 {
		header("历史记录")
		for i := 0; i < hpos && i < len(hist); i++ {
			p.rows = append(p.rows, queueRow{kind: rowHistory, index: i, song: hist[i]})
		}
	}
	// 正在播放。
	if m.st.Playing != nil {
		header("正在播放")
		p.rows = append(p.rows, queueRow{kind: rowCurrent, song: m.st.Playing.Song})
	}
	// 下一首播放：“上一首”回退出的前进位置播放优先级最高，排在该区域最前；
	// 其后为手动添加的下一首队列，播放顺序越远越靠下。均为空则不显示该区域。
	future := hist[min(hpos+1, len(hist)):]
	nextUp := q.NextUp
	if len(future)+len(nextUp) > 0 {
		header("下一首播放")
		for i, s := range future {
			p.rows = append(p.rows, queueRow{kind: rowHistory, index: hpos + 1 + i, song: s})
		}
		for i, s := range nextUp {
			p.rows = append(p.rows, queueRow{kind: rowNextUp, index: i, song: s})
		}
	}
	// 歌单后续：仅顺序/列表循环模式展示，从当前曲的下一首到歌单末尾，不考虑循环。
	if q.Mode != queue.ModeRandom && m.st.Playing != nil {
		if base, up := upcomingSongs(m.st); len(up) > 0 {
			header("歌单后续")
			for i, s := range up {
				p.rows = append(p.rows, queueRow{kind: rowUpcoming, index: base + i, song: s})
			}
		}
	}
}

// handleKey 处理弹窗自己的按键：移动光标、删除光标所在的曲目。
// 关闭（l/esc/b）与退出键由壳统一处理，其余键交还给壳按全局键处理。
func (p *queuePopup) handleKey(m *Model, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Up):
		p.moveCursor(-1)
	case key.Matches(msg, m.keys.Down):
		p.moveCursor(1)
	case key.Matches(msg, m.keys.Delete):
		p.deleteRow(m)
	default:
		return nil, false
	}
	return nil, true
}

// deleteRow 删除光标选中的曲目（通知后端执行）：历史/下一首队列/
// 歌单后续仅从对应队列移除；删除当前曲目则自动跳转下一首。
// 删除结果由后端推送的状态快照驱动重建，光标由 stateApplied 就近校正。
func (p *queuePopup) deleteRow(m *Model) {
	if len(p.rows) == 0 {
		return
	}
	row := p.rows[p.cursor]
	var section string
	switch row.kind {
	case rowHistory:
		section = ipc.SectionHistory
	case rowNextUp:
		section = ipc.SectionNextUp
	case rowUpcoming:
		section = ipc.SectionPlaylist
	case rowCurrent:
		section = ipc.SectionCurrent
	default: // 标题行，不可删除
		return
	}
	_ = m.srv.Send(ipc.TRemove, ipc.RemoveCmd{Section: section, Index: row.index})
}

// snapshot 把全部行拍平为纯数据快照，并带上滚动窗口。
func (p *queuePopup) snapshot(*Model) popupSnapshot {
	v := queuePopupView{cursor: p.cursor, offset: p.offset, height: p.height}
	for _, r := range p.rows {
		if r.kind == rowHeader {
			v.rows = append(v.rows, queueRowView{header: true, title: r.title})
			continue
		}
		v.rows = append(v.rows, queueRowView{
			text:    r.song.Name + " - " + r.song.Artists,
			current: r.kind == rowCurrent,
			dim:     r.kind == rowHistory || r.kind == rowUpcoming,
		})
	}
	return v
}

// upcomingSongs 返回歌单中当前曲之后的歌曲及其在歌单中的起始下标；
// 当前曲不在歌单中或已是歌单末尾时 songs 为空。
func upcomingSongs(st ipc.State) (base int, songs []netease.Song) {
	if st.Playing == nil {
		return 0, nil
	}
	for i, s := range st.Queue.Songs {
		if s.ID == st.Playing.Song.ID {
			if i+1 >= len(st.Queue.Songs) {
				return 0, nil
			}
			return i + 1, st.Queue.Songs[i+1:]
		}
	}
	return 0, nil
}
