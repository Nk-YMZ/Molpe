// 登录页：终端二维码。二维码会话由后端持有并轮询，本页只负责把二维码 URL 渲染为
// 字符画并维护状态行的帧动画；离开本页后定时器消息不再送达，动画自然停止。

package ui

import (
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/skip2/go-qrcode"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

// loginFrameInterval 状态行块状旋转帧的刷新间隔；仅在本页且二维码有效期间运行。
const loginFrameInterval = 150 * time.Millisecond

// loginScreen 是登录页。
type loginScreen struct {
	art         string // 二维码字符画
	renderedURL string // art 对应的二维码内容
	status      string
	frame       int  // 状态行动画帧序号
	ticking     bool // 帧动画定时器是否在运行
}

// qrArtMsg 二维码字符画渲染结果；url 用于丢弃过期渲染。
type qrArtMsg struct {
	url string
	art string
	err error
}

// loginTickMsg 状态行帧动画消息。
type loginTickMsg struct{}

// qrChanged 判断二维码会话是否发生变化（出现/消失/内容/状态码变化）。
func qrChanged(prev, cur *ipc.QRStatus) bool {
	if prev == nil || cur == nil {
		return prev != cur
	}
	return prev.URL != cur.URL || prev.Code != cur.Code
}

// update 处理本页自己的消息：二维码字符画渲染结果与帧动画定时器。
func (s *loginScreen) update(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case qrArtMsg:
		if msg.url == s.renderedURL {
			s.art = msg.art
			if msg.err != nil {
				s.status = "渲染二维码失败：" + msg.err.Error()
			}
		}
		return s.scheduleTick(m)
	case loginTickMsg:
		s.ticking = false
		s.frame++
		return s.scheduleTick(m)
	}
	return nil
}

// stateApplied 二维码会话变化时更新状态文案，内容变化时异步重新渲染字符画。
func (s *loginScreen) stateApplied(m *Model, prev, cur ipc.State) tea.Cmd {
	if !qrChanged(prev.QR, cur.QR) {
		return nil
	}
	return s.applyQR(m, cur.QR)
}

// applyQR 按后端的二维码会话更新状态文案；二维码内容变化时异步重新渲染字符画。
func (s *loginScreen) applyQR(m *Model, qr *ipc.QRStatus) tea.Cmd {
	if qr == nil {
		s.art, s.renderedURL, s.status = "", "", "正在获取二维码…"
		return nil
	}
	switch qr.Code {
	case netease.QRCodeExpired:
		s.status = "二维码已过期，按 r 刷新"
	case netease.QRCodeScanned:
		s.status = "已扫码，请在手机上确认登录"
	default:
		s.status = "请使用网易云音乐 App 扫码登录"
	}
	if qr.URL == s.renderedURL {
		return nil
	}
	s.renderedURL, s.art = qr.URL, ""
	url := qr.URL
	return func() tea.Msg {
		code, err := qrcode.New(url, qrcode.Medium)
		if err != nil {
			return qrArtMsg{url: url, err: err}
		}
		return qrArtMsg{url: url, art: code.ToSmallString(false)}
	}
}

// scheduleTick 安排帧动画的下一帧；仅二维码有效（未过期）时运行，过期后彻底停止。
func (s *loginScreen) scheduleTick(m *Model) tea.Cmd {
	if s.ticking || m.st.QR == nil || m.st.QR.Code == netease.QRCodeExpired {
		return nil
	}
	s.ticking = true
	return tea.Tick(loginFrameInterval, func(time.Time) tea.Msg { return loginTickMsg{} })
}

func (s *loginScreen) reload(*Model) tea.Cmd { return nil } // 登录页没有可重拉的数据

func (s *loginScreen) body(*Model) bodyView {
	return bodyView{kind: bodyLogin, login: loginView{art: s.art, status: s.status, frame: s.frame}}
}

func (s *loginScreen) help(m *Model) []key.Binding {
	return []key.Binding{m.keys.Quality, m.keys.Refresh}
}

func (s *loginScreen) embedsCover() bool { return false }
