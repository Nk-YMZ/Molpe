package server

// 本地歌曲（Song.Path 非空）的播放支持：来源是文件，全程不访问网络；等级与封面
// 从文件读出。打不开时不区分原因（被删、移动、损坏、磁盘未挂载），统一处理：
// 提示、跳到下一首、重新扫描歌单目录刷新队列；连续失败达到上限则停下等用户处理。

import (
	"os"
	"path/filepath"
	"strconv"

	"molpe/internal/ipc"
	"molpe/internal/library"
	"molpe/internal/netease"
)

// maxLocalFailures 是本地歌曲连续打不开多少首后停止自动跳过（整个目录不可用时不刷屏）。
const maxLocalFailures = 3

// localInfoResult 本地歌曲的等级与封面读取结果；seq 用于丢弃快速切歌时的过期结果。
type localInfoResult struct {
	seq    int
	songID int64
	level  string
	cover  string // 导出的封面文件路径，没有封面为空
}

// loadLocalInfo 异步读取本地歌曲的位深（高于 16 位按 hires 显示）并把内嵌封面导出到
// 缓存目录供界面与桌面环境使用：每次只保留当前这一张，切歌时删除上一张。
func (s *Server) loadLocalInfo(seq int, song netease.Song) {
	go func() {
		res := localInfoResult{seq: seq, songID: song.ID}
		if info, err := library.ReadInfo(song.Path); err == nil && info.BitsPerSample > 16 {
			res.level = "hires"
		} else if err == nil {
			res.level = "lossless"
		}
		if pic, err := library.ReadPicture(song.Path); err == nil && len(pic.Data) > 0 {
			ext := ".jpg"
			if pic.MIME == "image/png" {
				ext = ".png"
			}
			file := filepath.Join(s.dirs.Cache, "cover-"+strconv.Itoa(seq)+ext)
			if os.MkdirAll(s.dirs.Cache, 0o755) == nil && os.WriteFile(file, pic.Data, 0o644) == nil {
				res.cover = file
			}
		}
		s.results <- res
	}()
}

// handleLocalInfo 回填当前本地歌曲的等级与封面；切歌后的过期结果连同其文件丢弃。
func (s *Server) handleLocalInfo(r localInfoResult) {
	if r.seq != s.playSeq || s.playing == nil || s.playing.Song.ID != r.songID {
		if r.cover != "" {
			os.Remove(r.cover)
		}
		return
	}
	s.playing.Level = r.level
	if s.localCover != "" && s.localCover != r.cover {
		os.Remove(s.localCover)
	}
	s.localCover = r.cover
	s.playing.Song.CoverURL = ""
	if r.cover != "" {
		s.playing.Song.CoverURL = "file://" + r.cover
	}
	s.publishState()
	s.pushState()
}

// handleLocalFailure 本地歌曲打不开：提示并跳到队列里的下一首，同时重新扫描歌单
// 目录；连续失败达到上限时停止自动跳过，等用户刷新歌单或重新选歌。
func (s *Server) handleLocalFailure(song netease.Song) {
	if s.localFailures++; s.localFailures == 1 {
		s.pushNote("无法播放："+song.Name+"（文件不存在或无法读取），已跳过", true)
	}
	s.rescanPlaylist()
	if s.localFailures >= maxLocalFailures {
		s.stopPlayback("连续多首无法播放，已停止；按 r 刷新歌单")
		return
	}
	s.handleEnded()
}

// rescanResult 歌单目录重新扫描的结果。
type rescanResult struct {
	playlistID int64
	songs      []netease.Song
	err        error
}

// rescanPlaylist 在后台重新扫描当前本地歌单的目录；已有扫描在进行时不重复发起。
func (s *Server) rescanPlaylist() {
	p := s.queue.Playlist()
	if p.Dir == "" || s.rescanning {
		return
	}
	s.rescanning = true
	id := p.ID
	go func() {
		songs, err := s.library.Songs(p.Dir)
		s.results <- rescanResult{playlistID: id, songs: songs, err: err}
	}()
}

// handleRescan 用扫描结果替换队列里当前歌单的曲目（历史与当前曲不动），并通知
// 正在显示该歌单的页面重拉列表；期间已切换歌单的结果丢弃。
func (s *Server) handleRescan(r rescanResult) {
	s.rescanning = false
	p := s.queue.Playlist()
	if r.err != nil || p.ID != r.playlistID {
		return
	}
	s.queue.SetPlaylist(p, r.songs)
	s.saveQueue()
	s.pushState()
	s.push(ipc.NewMessage(0, ipc.TPlaylistChanged, ipc.PlaylistChangedMsg{PlaylistID: r.playlistID}))
}
