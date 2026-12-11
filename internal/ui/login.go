// 登录页：终端二维码。按 L 进入时后端才创建二维码会话并轮询，本页只负责把二维码
// URL 渲染为字符画并维护状态行的帧动画；返回时会话即取消，定时器消息不再送达，动画
// 自然停止。登录成功后自动返回上一级。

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

// update 处理本页自己的消息：页面按键、二维码字符画渲染结果与帧动画定时器。
func (s *loginScreen) update(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return s.handleKey(m, msg)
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

// handleKey 处理页面专属按键：b/esc 返回上一级并取消二维码会话。
// r 走壳的全局刷新，本页的 reload 随之重建二维码。
func (s *loginScreen) handleKey(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if key.Matches(msg, m.keys.Back) {
		m.pop()
		_ = m.srv.Send(ipc.TLoginCancel, nil)
	}
	return nil
}

// stateApplied 登录成功（账号出现）时自动返回上一级并重拉其数据；
// 否则按二维码会话变化更新状态文案，内容变化时异步重新渲染字符画。
func (s *loginScreen) stateApplied(m *Model, prev, cur ipc.State) tea.Cmd {
	if cur.Account != nil {
		m.pop()
		return m.current().reload(m)
	}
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

// reload 全局刷新（r）时让后端重建二维码（会话仍有效时原样推送）。
func (s *loginScreen) reload(m *Model) tea.Cmd {
	_ = m.srv.Send(ipc.TLoginStart, nil)
	return nil
}

func (s *loginScreen) body(*Model) bodyView {
	return bodyView{kind: bodyLogin, login: loginView{art: s.art, status: s.status, frame: s.frame}}
}

func (s *loginScreen) embedsCover() bool { return false }
