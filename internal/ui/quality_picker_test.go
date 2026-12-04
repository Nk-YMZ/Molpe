package ui

import (
	"bufio"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"molpe/internal/ipc"
	"molpe/internal/netease"
)

func qualityKey(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: code})
}

func TestQualityKeys(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "x")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	commands := make(chan ipc.Message, 1)
	state := ipc.State{Checked: true, Quality: "hires", QualitySelection: true}
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = ipc.Encode(conn, ipc.NewMessage(0, ipc.TState, state))
		msg, err := ipc.Decode(bufio.NewReader(conn))
		if err == nil {
			commands <- msg
		}
	}()
	client, _, err := ipc.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	m := Model{srv: client, st: state, keys: defaultKeyMap(), width: 80, height: 30, stack: []screen{&loginScreen{}}}
	m.handleKey(qualityKey('a'))
	if !m.qualityPicker.isOpen() || m.qualityPicker.list.cursor != 4 {
		t.Fatal("a 应打开音质弹窗，并定位到当前偏好")
	}
	m.handleKey(qualityKey(tea.KeyUp))
	m.handleKey(qualityKey(tea.KeyEnter))
	if m.qualityPicker.isOpen() {
		t.Fatal("确认后应关闭弹窗")
	}
	select {
	case msg := <-commands:
		var cmd ipc.QualityCmd
		if msg.Type != ipc.TSetQuality || msg.DecodeData(&cmd) != nil || cmd.Quality != "lossless" {
			t.Fatalf("发送的音质命令不符: %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("未发送音质选择")
	}
}

func TestQualityCancel(t *testing.T) {
	m := Model{stack: []screen{checkingScreen{}}, st: ipc.State{Quality: "hires", QualitySelection: true}, keys: defaultKeyMap(), height: 30}
	m.togglePopup(&m.qualityPicker)
	m.handleKey(qualityKey(tea.KeyEscape))
	if m.qualityPicker.isOpen() || m.st.Quality != "hires" {
		t.Fatal("取消应保持原音质")
	}
	m.st.QualitySelection = false
	m.handleKey(qualityKey('a'))
	if m.qualityPicker.isOpen() || !strings.Contains(m.note, "后端版本较旧") {
		t.Fatal("连接旧后端时应提示重启，避免静默忽略选择")
	}
}

func TestQualityRender(t *testing.T) {
	m := Model{stack: []screen{checkingScreen{}}, st: ipc.State{Quality: "hires", Playing: &ipc.Playing{Level: "lossless"}}, keys: defaultKeyMap(), width: 40, height: 14}
	m.togglePopup(&m.qualityPicker)
	out := strip(m.buildViewState().popup.render(testStyles(), m.width, m.height))
	for _, text := range []string{"选择音质", "Hi-Res", "当前偏好", "实际音质：无损"} {
		if !strings.Contains(out, text) {
			t.Fatalf("缺少 %q: %s", text, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if ansi.StringWidth(line) > m.width {
			t.Fatal("弹窗超出窗口宽度")
		}
	}
}

func TestQualityDecodeDetails(t *testing.T) {
	m := Model{stack: []screen{checkingScreen{}}, st: ipc.State{Quality: "hires", Playing: &ipc.Playing{Level: "lossless", Codec: "flac", SampleRate: 48000, SampleFormat: "s32"}}, keys: defaultKeyMap(), width: 80, height: 30}
	// 音质以接口等级为准：偏好 Hi-Res、接口给的是无损时，头部与弹窗都显示无损。
	if !strings.Contains(m.headerRight(), "无损") {
		t.Fatal("头部应以接口等级为准")
	}
	m.togglePopup(&m.qualityPicker)
	screen := strip(m.buildViewState().popup.render(testStyles(), m.width, m.height))
	for _, part := range []string{"实际音质：无损", "flac", "48 kHz", "s32"} {
		if !strings.Contains(screen, part) {
			t.Fatalf("缺少解码参数 %s", part)
		}
	}
	if strings.Contains(screen, "接口标记") {
		t.Fatal("不应再按解码参数校正音质或标注接口标记")
	}
}

// 头部音质在切歌取址期间沿用上一首的实际等级：无损切无损纹丝不动，
// 无损切 Hi-Res 只变一次，没有当前曲目时回到偏好。
func TestHeaderQualitySticky(t *testing.T) {
	m := Model{stack: []screen{checkingScreen{}}, keys: defaultKeyMap()}
	apply := func(st ipc.State) string {
		_ = m.applyState(st)
		return m.headerRight()
	}
	song := func(id int64, level string) *ipc.Playing {
		return &ipc.Playing{Song: netease.Song{ID: id}, Level: level}
	}
	lossless := ipc.State{Quality: "hires", Playing: song(1, "lossless")}
	if got := apply(lossless); !strings.Contains(got, "无损") || strings.Contains(got, "Hi-Res") {
		t.Fatalf("已知实际等级时应显示无损: %s", got)
	}
	// 切歌：后端先推“加载中”快照，新曲目的等级要取到播放地址才有。
	if got := apply(ipc.State{Quality: "hires", Loading: true, Playing: song(2, "")}); !strings.Contains(got, "无损") {
		t.Fatalf("切歌取址期间应沿用上一首的实际等级，不回退到偏好: %s", got)
	}
	if got := apply(ipc.State{Quality: "hires", Playing: song(2, "lossless")}); !strings.Contains(got, "无损") {
		t.Fatalf("新等级得知后应显示新等级: %s", got)
	}
	_ = apply(ipc.State{Quality: "hires", Loading: true, Playing: song(3, "")})
	if got := apply(ipc.State{Quality: "hires", Playing: song(3, "hires")}); !strings.Contains(got, "Hi-Res") {
		t.Fatalf("等级不同的歌曲应更新为新等级: %s", got)
	}
	if got := apply(ipc.State{Quality: "exhigh"}); !strings.Contains(got, "极高") {
		t.Fatalf("没有当前曲目时应回到偏好音质: %s", got)
	}
}
