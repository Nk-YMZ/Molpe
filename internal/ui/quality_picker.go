// 音质选择弹窗：五档音质，确认后由后端校验、持久化并按原进度重载当前歌曲。

package ui

import (
	"fmt"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// qualityPickerMaxInner 音质弹窗内容宽度上限（字符数）；窗口更窄时随之收窄。
const qualityPickerMaxInner = 44

type qualityPicker struct {
	popupBase
	list listModel[string]
}

func qualityPickerHeight(height int) int {
	return max(1, min(len(netease.QualityLevels()), height-10))
}

// open 列出五档音质，光标定位到当前偏好。
func (p *qualityPicker) open(m *Model) bool {
	p.list.SetItems(netease.QualityLevels())
	p.list.SetHeight(qualityPickerHeight(m.height))
	p.list.Select(func(level string) bool { return level == m.st.Quality })
	return true
}

func (p *qualityPicker) resize(m *Model) {
	p.list.SetHeight(qualityPickerHeight(m.height))
}

// handleKey 处理弹窗自己的按键：移动光标、回车应用音质。
// 关闭（a/esc/b）与退出键由壳统一处理。
func (p *qualityPicker) handleKey(m *Model, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Up):
		p.list.Move(-1)
	case key.Matches(msg, m.keys.Down):
		p.list.Move(1)
	case key.Matches(msg, m.keys.Top):
		p.list.GoTop()
	case key.Matches(msg, m.keys.Bottom):
		p.list.GoBottom()
	case key.Matches(msg, m.keys.Enter):
		level, ok := p.list.Selected()
		if !ok {
			return nil, true
		}
		if err := m.srv.Send(ipc.TSetQuality, ipc.QualityCmd{Quality: level}); err != nil {
			return m.setNote("切换音质失败："+err.Error(), true), true
		}
		p.setOpen(false)
		return nil, true
	default:
		return nil, false
	}
	return nil, true
}

// snapshot 产出列表与三行说明：当前偏好打在列表右列，列表下方是当前曲目的实际音质
// （以接口等级为准；解码参数仅作展示，供人工核对）与一句提示。
func (p *qualityPicker) snapshot(m *Model) popupSnapshot {
	actual := "播放后显示实际音质"
	if m.st.Loading {
		actual = "正在加载所选音质…"
	}
	details := ""
	if cur := m.st.Playing; cur != nil && !m.st.Loading && cur.Level != "" {
		actual = "当前歌曲实际音质：" + qualityLabel(cur.Level)
		if cur.SampleRate > 0 {
			details = fmt.Sprintf("解码 %s · %g kHz · %s", cur.Codec, float64(cur.SampleRate)/1000, cur.SampleFormat)
		}
	}
	return listPopupView{
		title:    "选择音质",
		maxInner: qualityPickerMaxInner,
		list: p.list.snapshot(func(_ int, level string) listItemView {
			it := listItemView{primary: qualityLabel(level)}
			if level == m.st.Quality {
				it.right = "当前偏好"
			}
			return it
		}),
		notes: []string{actual, details},
		hint:  "可用音质取决于歌曲资源与账号权限",
	}
}
