package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"molpe/internal/library"
	"molpe/internal/netease"
)

// 本地歌单端到端：目录里的坏文件/缺失文件被跳过并触发重扫，可播的文件不取地址直接
// 开播，等级与歌词从文件读出，全程不碰网易云客户端（client 为 nil，访问即 panic）。
func TestLocalPlaylist(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("未安装 mpv，跳过本地播放集成测试")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("本地播放集成测试需要 ffmpeg 生成 24-bit FLAC")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "本地")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "a.flac")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "3",
		"-c:a", "flac", "-sample_fmt", "s32", "-bits_per_raw_sample", "24",
		"-metadata", "title=本地曲", "-metadata", "artist=甲", "-metadata", "lyrics=[00:00.50]你好",
		source).CombinedOutput(); err != nil {
		t.Fatalf("生成测试音频失败: %v: %s", err, out)
	}
	// 队列里带一首目录中并不存在的歌：播放失败后应被跳过，重扫后从队列里消失。
	missing := netease.Song{ID: library.ID(filepath.Join(dir, "gone.flac")), Name: "已删除", Path: filepath.Join(dir, "gone.flac")}

	s := qualityServer(t)
	s.dirs.Cache = t.TempDir()
	s.results = make(chan any, 32)
	s.library = library.New([]string{root})
	playlists := s.library.Playlists()
	if len(playlists) != 1 || playlists[0].Name != "本地" || playlists[0].TrackCount != 1 {
		t.Fatalf("本地歌单扫描不对: %+v", playlists)
	}
	songs, err := s.library.Songs(dir)
	if err != nil || len(songs) != 1 || songs[0].Name != "本地曲" || songs[0].Artists != "甲" || songs[0].Path != source {
		t.Fatalf("本地歌曲读取不对: %+v err=%v", songs, err)
	}
	all := append([]netease.Song{missing}, songs...)
	s.queue.SetPlaylist(playlists[0], all)
	s.queue.Play(missing)
	defer func() {
		if s.player != nil {
			s.player.Close()
		}
	}()
	s.playSong(missing)
	// loadfile 被接受不等于在放：mpv 确认加载完成之前对外保持加载中（位置冻结、不可跳转）。
	if !s.state().Loading {
		t.Fatal("mpv 确认加载前应保持加载中")
	}

	// 依次处理结果，直到可播的那首加载完成、等级与歌词回填、目录重扫完成。
	deadline := time.Now().Add(15 * time.Second)
	var played, info, lyrics, rescanned bool
	for time.Now().Before(deadline) && !(played && info && lyrics && rescanned) {
		select {
		case res := <-s.results:
			s.handleResult(res)
			switch res.(type) {
			case playerPlaybackResult:
				played = true
			case localInfoResult:
				info = true
			case lyricsResult:
				lyrics = true
			case rescanResult:
				rescanned = true
			}
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !played || !info || !lyrics || !rescanned {
		t.Fatalf("本地播放链路未在时限内完成: played=%v info=%v lyrics=%v rescanned=%v", played, info, lyrics, rescanned)
	}
	if s.playing == nil || s.playing.Song.Path != source || s.playing.Level != "hires" || s.state().Loading || s.retrySong != nil {
		t.Fatalf("应跳过缺失文件并开播存在的文件，加载完成后不再是加载中: %+v loading=%v opening=%v", s.playing, s.loading, s.opening)
	}
	if len(s.lyrics) != 1 || s.lyrics[0].Text != "你好" || s.lyricsSongID != songs[0].ID {
		t.Fatalf("歌词应来自文件: %+v", s.lyrics)
	}
	if s.localFailures != 0 {
		t.Fatalf("成功开播后连续失败计数应归零: %d", s.localFailures)
	}
	if got := s.queue.Songs(); len(got) != 1 || got[0].Path != source {
		t.Fatalf("重扫后队列里的歌单应与目录一致: %+v", got)
	}
	if cur, _ := s.queue.Current(); cur.Path != source {
		t.Fatalf("队列当前曲应为存在的文件: %+v", cur)
	}

	// 连续打不开达到上限：停止自动跳过并清空当前曲，等用户处理。
	for i := 1; i < maxLocalFailures; i++ {
		s.handleLocalFailure(songs[0])
		if s.playing == nil {
			t.Fatalf("第 %d 次失败不应停止", i)
		}
	}
	s.handleLocalFailure(songs[0])
	if s.playing != nil || s.paused || s.localFailures != maxLocalFailures {
		t.Fatalf("达到上限应停止并清空当前曲: playing=%+v paused=%v failures=%d", s.playing, s.paused, s.localFailures)
	}
}
