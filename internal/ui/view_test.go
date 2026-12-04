package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// strip 剥离 ANSI 转义序列，便于断言纯文本。
func strip(s string) string { return ansi.Strip(s) }

func testStyles() styles {
	// 渲染测试禁用 ANSI 转义，便于断言纯文本。
	return newStyles(DefaultTheme())
}

func TestRenderListCursorGlyph(t *testing.T) {
	sty := testStyles()
	l := listView{items: []listItemView{
		{index: "1", primary: "甲"},
		{index: "2", primary: "乙"},
		{index: "3", primary: "丙"},
	}, cursor: 1}
	out := strip(renderList(l, sty, 80))
	lines := strings.Split(out, "\n")
	if len(lines) != 3 {
		t.Fatalf("行数不符: %d", len(lines))
	}
	if !strings.Contains(lines[1], "▌") || !strings.Contains(lines[1], "乙") {
		t.Errorf("选中行缺少光标符号: %q", lines[1])
	}
	if strings.Contains(lines[0], "▌") {
		t.Errorf("未选中行不应有光标符号: %q", lines[0])
	}
}

func TestRenderListColumns(t *testing.T) {
	sty := testStyles()
	l := listView{items: []listItemView{
		{index: "1", primary: "歌名", secondary: "艺术家", right: "03:45"},
		{index: "2", primary: "另一首歌", secondary: "某人", right: "12:06"},
	}, cursor: 0}
	out := strip(renderList(l, sty, 80))
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatalf("行数不符: %d", len(lines))
	}
	// 列网格：两行等宽，右列对齐到同一列。
	w0, w1 := ansi.StringWidth(lines[0]), ansi.StringWidth(lines[1])
	if w0 != w1 {
		t.Errorf("各行块宽应一致: %d vs %d", w0, w1)
	}
	col0 := ansi.StringWidth(lines[0][:strings.Index(lines[0], "03:45")])
	col1 := ansi.StringWidth(lines[1][:strings.Index(lines[1], "12:06")])
	if col0 != col1 {
		t.Errorf("右列应对齐: 列 %d vs %d", col0, col1)
	}
	// 宽屏居中：块宽限 72，两侧留白。
	if !strings.HasPrefix(lines[0], "    ") {
		t.Errorf("宽屏时列表块应居中缩进: %q", lines[0])
	}
	// 窄屏：列宽收缩且不超出窗口。
	narrow := strip(renderList(l, sty, 30))
	for _, line := range strings.Split(narrow, "\n") {
		if w := ansi.StringWidth(line); w > 30 {
			t.Errorf("窄屏行宽不应超出窗口: %d: %q", w, line)
		}
	}
}

func TestRenderStatusIcon(t *testing.T) {
	sty := testStyles()
	playing := statusView{playing: true, track: "歌 - 手"}
	paused := statusView{playing: true, paused: true, track: "歌 - 手"}
	// 指示区宽度固定、与曲名隔两格：曲名起始列不随播放/暂停变动，也不贴屏幕边缘。
	col := func(s string) int { return ansi.StringWidth(s[:strings.Index(s, "歌")]) }
	line, pline := strip(renderStatus(playing, 80, sty)), strip(renderStatus(paused, 80, sty))
	if i, j := col(line), col(pline); i != j || i != 7 {
		t.Fatalf("曲名起始列应固定为 7: 播放 %d / 暂停 %d", i, j)
	}
	// 暂停：音符全部落在歌名行、不再跳动，舞台行留空。
	if renderStage(paused, sty) != "" || !strings.HasPrefix(pline, " ♪♫♪♫  歌") {
		t.Errorf("暂停时音符应静止于歌名行: 舞台 %q / 歌名行 %q", renderStage(paused, sty), pline)
	}
	// 播放：一部分音符跳到舞台行，同一列上下两排互斥。
	up, down := statusRows(playing, sty)
	u, d := []rune(strip(up)), []rune(strip(down))
	if strings.TrimSpace(up) == "" || len(u) != len(d) {
		t.Fatalf("上下两排应等宽且舞台行有音符: %q / %q", up, down)
	}
	for i := range u {
		if (u[i] != ' ') == (d[i] != ' ') {
			t.Errorf("第 %d 列上下两排应互斥: %q / %q", i, up, down)
		}
	}
	idle := strip(renderStatus(statusView{}, 80, sty))
	if !strings.Contains(idle, "未在播放") {
		t.Errorf("空闲状态不符: %q", idle)
	}
	if got := strip(renderStatus(statusView{err: "出错了"}, 80, sty)); !strings.Contains(got, "出错了") {
		t.Errorf("错误应整行替换: %q", got)
	}
	// 右侧时间右对齐到窗口右缘；曲名过长时截断给时间让位。
	out := strip(renderStatus(statusView{playing: true, track: "歌 - 手", elapsed: 95, duration: 220}, 40, sty))
	if !strings.HasSuffix(out, "01:35 / 03:40") || ansi.StringWidth(out) != 40 {
		t.Errorf("时间应右对齐: %q", out)
	}
	out = strip(renderStatus(statusView{playing: true, track: strings.Repeat("长", 60), elapsed: 95, duration: 220}, 40, sty))
	if !strings.Contains(out, "…") || !strings.HasSuffix(out, "01:35 / 03:40") || ansi.StringWidth(out) != 40 {
		t.Errorf("过长曲名应截断且时间仍右对齐: %q", out)
	}
}

// 四个音符跳起的一组逐拍轮转（每两拍移动一列），每个音符跳起 1.2 秒、落下 1.2 秒。
func TestDancingNotes(t *testing.T) {
	var ups []string
	for k := range 4 {
		up, down := statusRows(statusView{playing: true, frame: 2 * k}, testStyles())
		ups = append(ups, strip(up))
		if u, d := []rune(strip(up)), []rune(strip(down)); len(u) != 4 || len(d) != 4 || strings.Count(strip(up)+strip(down), " ") != 4 {
			t.Fatalf("上下两排应各 4 列且合起来恰好 4 个音符: %q / %q", up, down)
		}
	}
	if want := "♪♫  |♪  ♫|  ♪♫| ♫♪ "; strings.Join(ups, "|") != want {
		t.Fatalf("跳起的音符应逐拍轮转:\n got %q\nwant %q", ups, want)
	}
}

func TestRenderLyricsWindow(t *testing.T) {
	sty := testStyles()
	lines := []string{"一", "二", "三", "四", "五", "六", "七"}
	out := strip(renderLyrics(lines, 3, 5, 0, sty))
	got := strings.Split(out, "\n")
	if len(got) != 5 {
		t.Fatalf("歌词区应为 5 行: %d", len(got))
	}
	if got[2] != "四" || got[0] != "二" || got[4] != "六" {
		t.Errorf("当前句应居中: %v", got)
	}
	// 第一句未开始：按第一句居中排版但不高亮，上方留空。
	out = strip(renderLyrics(lines, -1, 5, 0, sty))
	got = strings.Split(out, "\n")
	if got[0] != "" || got[2] != "一" {
		t.Errorf("前奏排版不符: %v", got)
	}
}

func TestRenderLyricsGradient(t *testing.T) {
	sty := testStyles()
	// 文本统一为同一字符，渲染结果的差异只来自颜色。
	lines := []string{"词", "词", "词", "词", "词", "词", "词", "词", "词"}
	// 9 行窗口、当前句居中：上侧 4 句颜色应逐行变暗且互不重复。
	got := strings.Split(renderLyrics(lines, 4, 9, 0, sty), "\n")
	if len(got) != 9 {
		t.Fatalf("歌词区应为 9 行: %d", len(got))
	}
	seen := map[string]int{}
	for _, i := range []int{5, 6, 7, 8} { // 当前句之下，距离 1-4
		if _, dup := seen[got[i]]; dup {
			t.Errorf("第 %d 行与其他行颜色重复，渐变应逐行不同", i)
		}
		seen[got[i]] = i
	}
	// 上下对称位置（与当前句等距）的颜色应一致。
	if got[3] != got[5] || got[2] != got[6] || got[1] != got[7] || got[0] != got[8] {
		t.Error("与当前句等距的行应使用相同颜色")
	}
	// 渐变不可用时回退两档：相邻句前景色、远端微光色。
	plain := sty
	plain.lyricRamp = nil
	fb := strings.Split(renderLyrics(lines, 4, 9, 0, plain), "\n")
	if fb[3] == fb[0] {
		t.Error("回退时相邻句与最远端应分属前景/微光两档")
	}
}

func TestRenderProgress(t *testing.T) {
	sty := testStyles()
	if got := renderProgress(progressView{}, 80, sty); got != "" {
		t.Errorf("无播放时应留空: %q", got)
	}
	out := strip(renderProgress(progressView{pos: 30, dur: 100, ok: true}, 80, sty))
	fill, head, empty := strings.Count(out, "━"), strings.Count(out, "╸"), strings.Count(out, "─")
	if fill+head+empty != 80 || head != 1 {
		t.Errorf("进度线应整宽 80 且只有一个播放头: fill=%d head=%d empty=%d", fill, head, empty)
	}
	// 30% 进度，已播放部分约占三成。
	if fill < 21 || fill > 25 {
		t.Errorf("进度比例不符: fill=%d/80", fill)
	}
}

// 底部帮助行由壳层固定、右对齐到窗口右缘：顺序为 上一首/下一首、下一首播放、音量、后台、退出、帮助。
func TestRenderHint(t *testing.T) {
	m := Model{keys: defaultKeyMap(), stack: []screen{&songsScreen{}}}
	out := strip(renderHint(m.buildViewState().helpBindings, 80, testStyles()))
	if want := "[ ] 上一首/下一首  n 下一首播放  +/- 音量  Q 后台  q 退出  ? 帮助"; !strings.HasSuffix(out, want) || ansi.StringWidth(out) != 80 {
		t.Fatalf("帮助行应右对齐到 80 列:\n got %q", out)
	}
}

// 弹窗打开时：弹窗居中于帮助行以上，帮助行仍是最后一行，总行数等于窗口高度。
func TestRenderRootWithPopup(t *testing.T) {
	m := Model{keys: defaultKeyMap(), stack: []screen{&playlistsScreen{}}, width: 80, height: 30}
	m.togglePopup(&m.qualityPicker)
	lines := strings.Split(strip(renderRoot(m.buildViewState(), testStyles())), "\n")
	if len(lines) != 30 || !strings.Contains(lines[29], "? 帮助") {
		t.Fatalf("弹窗应占前 29 行、帮助行在最后一行: 行数 %d, 末行 %q", len(lines), lines[len(lines)-1])
	}
}

func TestRenderContentAnchorsBottom(t *testing.T) {
	sty := testStyles()
	s := viewState{
		width: 80, height: 20, lyricLines: 3, gapAbove: 1, gapBelow: 1, playbackGapBelow: 1,
		body:     bodyView{kind: bodyList, list: listView{items: []listItemView{{primary: "甲"}, {primary: "乙"}}, cursor: 0}},
		progress: progressView{pos: 30, dur: 100, ok: true},
		status:   statusView{playing: true, track: "歌 - 手", elapsed: 30, duration: 100},
	}
	lines := strings.Split(strip(renderContent(s, sty)), "\n")
	if len(lines) != 20 {
		t.Fatalf("总行数应恒等于窗口高度: %d", len(lines))
	}
	// 底部锚定：歌名行在上（右侧带时间）、进度线在下，播放信息块之后留一行间距。
	if !strings.Contains(lines[16], "歌 - 手") || !strings.HasSuffix(lines[16], "00:30 / 01:40") {
		t.Errorf("歌名行应在进度线上方并带时间: %q", lines[16])
	}
	if !strings.Contains(lines[17], "━") {
		t.Errorf("进度线应紧邻歌名行下方: %q", lines[17])
	}
	if strings.TrimSpace(lines[18]) != "" {
		t.Errorf("播放信息块下方应留一行空白: %q", lines[18])
	}
	if !strings.Contains(lines[0], "木末") {
		t.Errorf("头部应在第 1 行: %q", lines[0])
	}
	// 第 2 行为整宽分隔线。
	if w := ansi.StringWidth(strings.TrimRight(lines[1], " ")); w != 80 {
		t.Errorf("分隔线应为整宽 80: 宽 %d: %q", w, lines[1])
	}
}
