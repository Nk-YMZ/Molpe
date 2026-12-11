package server

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"molpe/internal/config"
	"molpe/internal/ipc"
	"molpe/internal/netease"
	"molpe/internal/player"
	"molpe/internal/queue"
)

func qualityServer(t *testing.T) *Server {
	t.Helper()
	return &Server{
		cfg:     config.DefaultConfig(),
		dirs:    config.Dirs{Config: t.TempDir()},
		client:  testClient(t),
		quality: "lossless",
		queue:   queue.New(nil, queue.ModeLoop, queue.Options{}),
	}
}

// testClient 建一个不带登录凭据、不会发请求的网易云客户端（快照要读它的连通性标记）。
func testClient(t *testing.T) *netease.Client {
	t.Helper()
	c, err := netease.NewClient(filepath.Join(t.TempDir(), "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestQualitySave(t *testing.T) {
	s := qualityServer(t)
	for _, level := range netease.QualityLevels() {
		s.handleMessage(ipc.NewMessage(0, ipc.TSetQuality, ipc.QualityCmd{Quality: level}))
		cfg, err := config.LoadConfig(s.dirs.Config)
		if err != nil || cfg.Quality != level || s.state().Quality != level {
			t.Fatalf("音质未同步到配置及快照: %q, %v", level, err)
		}
	}
	for _, level := range []string{"", "invalid", "HIRES"} {
		s.setQuality(level)
		if s.quality != "hires" || s.cfg.Quality != "hires" {
			t.Fatal("非法音质不应改变偏好")
		}
	}
}

func TestQualitySaveError(t *testing.T) {
	s := qualityServer(t)
	s.dirs.Config = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(s.dirs.Config, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.setQuality("hires")
	if s.quality != "lossless" || s.cfg.Quality != "lossless" {
		t.Fatal("保存失败时不应改变正在使用的音质")
	}
	s.cfgErr = errors.New("配置损坏")
	s.dirs.Config = t.TempDir()
	s.setQuality("hires")
	if s.quality != "lossless" {
		t.Fatal("不应覆盖损坏的配置")
	}
}

func TestQualityReload(t *testing.T) {
	for _, paused := range []bool{true, false} {
		s := qualityServer(t)
		client, err := netease.NewClient(filepath.Join(t.TempDir(), "session.json"))
		if err != nil {
			t.Fatal(err)
		}
		s.client, s.results = client, make(chan any, 8)
		song := netease.Song{ID: 1, Name: "测试曲", Duration: 100 * time.Second}
		s.queue.SetPlaylist(netease.Playlist{}, []netease.Song{song})
		s.queue.Play(song)
		before := s.queue.Snapshot()
		s.playing = &ipc.Playing{Song: song, Level: "lossless"}
		s.paused = paused
		s.anchor.set(37, paused)
		s.setQuality("hires")
		if s.startOffset < 37*time.Second || s.startOffset > 38*time.Second || s.paused != paused || !s.loading {
			t.Fatalf("切换应保留进度与暂停意图: offset=%v paused=%v", s.startOffset, s.paused)
		}
		offset, oldSeq := s.startOffset, s.playSeq
		s.setQuality("exhigh")
		if s.startOffset != offset || s.startOffsetSeq != s.playSeq || s.playSeq <= oldSeq {
			t.Fatal("连续切换应保留原定位并作废旧请求")
		}
		s.handleSongURL(songURLResult{seq: oldSeq, err: errors.New("过期结果")})
		if !s.loading || s.quality != "exhigh" || s.playing.Level != "" {
			t.Fatal("旧请求不得改变新音质或伪造实际等级")
		}
		if !reflect.DeepEqual(before, s.queue.Snapshot()) {
			t.Fatal("切换音质不应改变队列或历史")
		}
	}
}

func TestQualityGap(t *testing.T) {
	s := qualityServer(t)
	song := netease.Song{ID: 1, Duration: time.Minute}
	s.gapSong, s.playing, s.paused = &song, &ipc.Playing{Song: song}, true
	s.setQuality("hires")
	if s.gapSong == nil || s.loading || !s.paused || s.quality != "hires" {
		t.Fatal("切换音质应保留歌曲间隔，待到期后按新音质播放")
	}
}

// 模拟接口返回音频地址，验证新流定位、暂停和实际音质回填。
func TestQualityStream(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("未安装 mpv，跳过音质切换集成测试")
	}
	s := qualityServer(t)
	client, err := netease.NewClient(filepath.Join(t.TempDir(), "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := player.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s.client, s.results, s.player = client, make(chan any, 8), p
	s.playing = &ipc.Playing{Song: netease.Song{ID: 1, Duration: 100 * time.Second}, Level: "lossless"}
	s.paused = true
	s.anchor.set(37, true)
	s.setQuality("hires")
	s.handleSongURL(songURLResult{
		seq:  s.playSeq,
		song: s.playing.Song,
		url:  &netease.SongURL{URL: "av://lavfi:sine=frequency=440:duration=100", Level: "lossless"},
	})
	time.Sleep(500 * time.Millisecond)
	pos, err := p.Position()
	if err != nil || pos < 36.5 || pos > 37.5 {
		t.Fatalf("新流应保持在 37s: %.3f, %v", pos, err)
	}
	time.Sleep(300 * time.Millisecond)
	pos2, err := p.Position()
	if err != nil || pos2-pos > .1 || !s.paused || s.loading {
		t.Fatal("暂停中的音质切换不应自行播放")
	}
	if s.state().Quality != "hires" || s.playing.Level != "lossless" {
		t.Fatal("应保留 Hi-Res 偏好，同时报告接口返回的无损等级")
	}
}

// mpv 加载完成/跳转恢复后回填解码参数并校准进度锚点：来源不匹配的旧流结果
// 丢弃，跳转后的恢复事件按实际位置重新对齐锚点。
func TestPlaybackUpdate(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("需要 mpv")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("解码参数集成测试需要 ffmpeg 生成 24-bit FLAC")
	}
	source := filepath.Join(t.TempDir(), "sample24.flac")
	if output, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "12", "-c:a", "flac", "-sample_fmt", "s32", "-bits_per_raw_sample", "24", source).CombinedOutput(); err != nil {
		t.Fatalf("生成 FLAC: %s %v", output, err)
	}
	p, err := player.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := qualityServer(t)
	s.player, s.results = p, make(chan any, 16)
	s.playing = &ipc.Playing{Song: netease.Song{ID: 1, Duration: 12 * time.Second}, Level: "lossless"}
	s.playURL = source
	s.paused = true
	p.SetEventCallback(func(event, reason string) {
		if event != "end-file" {
			select {
			case s.results <- playerPlaybackResult{source: p}:
			default:
			}
		}
	})
	if err := p.Load(source, 0, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for s.playing.SampleRate == 0 {
		select {
		case result := <-s.results:
			s.handleResult(result)
		case <-deadline:
			t.Fatal("未收到解码参数")
		}
	}
	// 解码参数如实回填；接口等级原样保留，不再按解码参数校正。
	if s.playing.Level != "lossless" || s.playing.Codec != "flac" || s.playing.SampleRate != 48000 || s.playing.SampleFormat != "s32" {
		t.Fatalf("应回填 24-bit/48 kHz FLAC 的解码参数并保留接口等级: %+v", s.playing)
	}
	// 来源不匹配的结果不能覆盖当前曲目。
	s.playURL = "https://example.test/new-stream"
	s.playing.SampleRate = 0
	s.handlePlaybackUpdate(playerPlaybackResult{source: p})
	if s.playing.SampleRate != 0 {
		t.Fatal("旧流结果应丢弃")
	}
	s.playURL = source
	s.seekTo(5 * time.Second)
	// 把本地锚点故意移走，验证 mpv 的恢复事件会重新对齐。
	s.anchor.set(0, true)
	deadline = time.After(5 * time.Second)
	for {
		select {
		case result := <-s.results:
			s.handleResult(result)
			pos, _ := s.anchor.get()
			if pos >= 4.8 && pos <= 5.2 {
				return
			}
		case <-deadline:
			t.Fatal("跳转恢复后锚点未对齐")
		}
	}
}
