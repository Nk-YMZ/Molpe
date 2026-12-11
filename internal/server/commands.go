package server

import (
	"errors"
	"fmt"
	"time"

	"molpe/internal/ipc"
	"molpe/internal/netease"
	"molpe/internal/queue"
)

// errOffline / errNotLoggedIn 是歌单与歌曲请求里在线部分不可用的两种原因，前端据
// Offline 字段把前者显示为「网络不可用，按 r 重试」、后者显示为「未登录，按 L 登录」。
var (
	errOffline     = errors.New("网络不可用")
	errNotLoggedIn = errors.New("未登录")
)

// playlistsResult 歌单列表请求结果；id 与请求配对，offline 表示应答按离线给出。
type playlistsResult struct {
	id        int
	playlists []netease.Playlist
	err       error
	offline   bool
}

// songsResult 歌单歌曲请求结果；id 与请求配对，offline 同上。
type songsResult struct {
	id         int
	playlistID int64
	songs      []netease.Song
	err        error
	offline    bool
}

// handleMessage 分发前端命令与数据请求。
func (s *Server) handleMessage(msg ipc.Message) {
	switch msg.Type {
	case ipc.TGetPlaylists:
		s.handleGetPlaylists(msg.ID)
	case ipc.TGetSongs:
		var c ipc.GetSongsCmd
		if msg.DecodeData(&c) == nil {
			s.handleGetSongs(msg.ID, c.Playlist)
		}
	case ipc.TPlaySong:
		var c ipc.PlaySongCmd
		if msg.DecodeData(&c) == nil {
			// 手动点歌：更新歌单队列并记录历史；下一首播放队列保留。
			// 点歌是明确的播放意图，解除暂停状态与歌曲间隔。
			s.cancelGap()
			s.cancelRetry()
			s.queue.SetPlaylist(c.Playlist, c.Songs)
			s.queue.Play(c.Song)
			s.paused = false
			s.saveQueue()
			s.playSong(c.Song)
		}
	case ipc.TPlayNext:
		var c ipc.PlayNextCmd
		if msg.DecodeData(&c) == nil {
			s.queue.PlayNext(c.Song)
			s.saveQueue()
			s.pushNote("已加入下一首播放："+c.Song.Name, false)
			s.pushState()
		}
	case ipc.TToggle:
		s.toggle()
	case ipc.TNext:
		s.nextSong()
	case ipc.TPrev:
		s.prevSong()
	case ipc.TCycleMode:
		s.cycleMode()
	case ipc.TVolumeDelta:
		var c ipc.VolumeCmd
		if msg.DecodeData(&c) == nil {
			s.adjustVolume(c.Delta)
		}
	case ipc.TSeek:
		var c ipc.SeekCmd
		if msg.DecodeData(&c) == nil {
			s.seekBy(time.Duration(c.OffsetMs) * time.Millisecond)
		}
	case ipc.TRemove:
		var c ipc.RemoveCmd
		if msg.DecodeData(&c) == nil {
			s.handleRemove(c)
		}
	case ipc.TRefresh:
		s.refresh()
	case ipc.TSetTheme:
		var c ipc.ThemeCmd
		if msg.DecodeData(&c) == nil {
			// 主题名由后端随配置统一落盘，避免前后端双写配置互相覆盖。
			s.cfg.Theme = c.Name
			s.saveConfig()
		}
	case ipc.TSetQuality:
		var c ipc.QualityCmd
		if msg.DecodeData(&c) == nil {
			s.setQuality(c.Quality)
		}
	case ipc.TLoginStart:
		s.startLogin()
	case ipc.TLoginCancel:
		s.cancelLogin()
	case ipc.TShutdown:
		s.shutdown()
	}
}

// refresh 全局刷新（前端 r 键，自救入口）：重新对齐后端持有的状态并推送
// 全量快照。幂等、不中断播放与队列：催动等待中的网络重试、重置歌词重试预算、
// 重新确认登录态（这是唯一的主动网络探测；确认已登录则为缺歌词的
// 当前曲目补拉，见 handleLogin）。
func (s *Server) refresh() {
	if s.retrySong != nil {
		// 等待网络重试中：立即重试，不等定时器。
		s.retryNow()
	}
	s.lyricsAttempt = 0 // 手动刷新：重试预算归零，此前因失败放弃的歌词可再次补拉
	s.checkLogin(false)
	s.pushState()
}

// offlineNow 报告是否标记着离线；是则顺带发起一次登录态探测，让网络恢复能被发现
// （探测成功即清除标记，快照翻转后前端重拉）。已标记离线时数据请求不再发注定失败的
// 在线请求，直接按离线应答。
func (s *Server) offlineNow() bool {
	if !s.client.Offline() {
		return false
	}
	s.checkLogin(false)
	return true
}

// handleGetPlaylists 异步拉取歌单并应答：本地歌单始终返回，在线歌单需要已登录；
// 登录态尚未确认时不报错（前端在确认结论出来后重拉）。
func (s *Server) handleGetPlaylists(id int) {
	account, checked, offline := s.account, s.checked, s.offlineNow()
	go func() {
		res := playlistsResult{id: id, playlists: s.library.Playlists(), offline: offline}
		switch {
		case offline:
			// 断网启动时账号未经确认为空：说「网络不可用」而不是「未登录」。
			res.err = errOffline
		case account == nil:
			if checked {
				res.err = errNotLoggedIn
			}
		default:
			online, err := s.client.UserPlaylists(account.ID)
			res.playlists, res.err = append(online, res.playlists...), err
		}
		s.results <- res
	}()
}

// handleGetSongs 异步拉取歌单歌曲并应答：在线歌单请求接口，本地歌单扫描目录；
// 已标记离线时同 handleGetPlaylists。
func (s *Server) handleGetSongs(id int, playlist netease.Playlist) {
	offline := playlist.Dir == "" && s.offlineNow()
	go func() {
		var songs []netease.Song
		var err error
		switch {
		case offline:
			err = errOffline
		case playlist.Dir != "":
			songs, err = s.library.Songs(playlist.Dir)
		default:
			songs, err = s.client.PlaylistSongs(playlist.ID)
		}
		s.results <- songsResult{id: id, playlistID: playlist.ID, songs: songs, err: err, offline: offline}
	}()
}

// cycleMode 在顺序播放 → 列表循环 → 随机播放之间切换。
func (s *Server) cycleMode() {
	switch s.queue.Mode() {
	case queue.ModeSequential:
		s.queue.SetMode(queue.ModeLoop)
	case queue.ModeLoop:
		s.queue.SetMode(queue.ModeRandom)
	default:
		s.queue.SetMode(queue.ModeSequential)
	}
	s.saveQueue()
	s.pushState()
}

// adjustVolume 按步进调整音量（0-100），应用到播放器与桌面环境；
// 配置统一在退出时落盘，运行期间不写盘。
func (s *Server) adjustVolume(delta int) {
	v := max(0, min(100, s.volume+delta))
	if v == s.volume {
		return
	}
	s.volume = v
	s.cfg.Volume = &v
	if s.player != nil {
		if err := s.player.SetVolume(v); err != nil {
			s.pushNote(err.Error(), true)
		}
	}
	if s.mpris != nil {
		s.mpris.SetVolume(float64(v) / 100)
	}
	s.pushState()
}

// handleRemove 删除队列条目：历史/下一首队列/歌单后续仅从对应队列移除；
// 删除当前曲目则自动跳转下一首，无可播歌曲时停止播放。
func (s *Server) handleRemove(c ipc.RemoveCmd) {
	switch c.Section {
	case ipc.SectionHistory:
		s.queue.RemoveHistory(c.Index)
	case ipc.SectionNextUp:
		s.queue.RemoveNextUp(c.Index)
	case ipc.SectionPlaylist:
		s.queue.RemovePlaylist(c.Index)
	case ipc.SectionCurrent:
		s.removeCurrent()
		return
	default:
		return
	}
	s.saveQueue()
	s.pushState()
}

// removeCurrent 移除当前播放曲并自动跳转下一首；暂停状态随之解除。
func (s *Server) removeCurrent() {
	s.cancelGap()
	s.cancelRetry()
	s.queue.RemoveCurrent()
	song, ok := s.queue.Next()
	s.saveQueue()
	if !ok {
		// 没有可播放的下一首：停止播放并关闭播放器。
		if s.player != nil {
			s.player.Close()
			s.player = nil
			s.playerExited = nil
		}
		s.stopPlayback("队列已播完")
		return
	}
	s.paused = false // 删除当前曲即切歌，暂停状态随之解除
	s.playSong(song)
}

// errText 把 error 转成响应里的错误文本，nil 为空串。
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// handleResult 处理异步请求结果。
func (s *Server) handleResult(res any) {
	switch r := res.(type) {
	case songURLResult:
		s.handleSongURL(r)
	case lyricsResult:
		s.handleLyrics(r)
	case lyricsRetryResult:
		s.handleLyricsRetry(r)
	case gapExpiredResult:
		s.gapExpired(r.seq)
	case retryResult:
		s.handleRetry(r)
	case playerPlaybackResult:
		s.handlePlaybackUpdate(r)
	case playerErrorResult:
		s.handlePlayerError()
	case openTimeoutResult:
		s.handleOpenTimeout(r)
	case mprisSeekResult:
		s.seekBy(time.Duration(r.offsetMicros) * time.Microsecond)
	case mprisSetPositionResult:
		// 协议要求 TrackId 与当前曲目匹配，不匹配忽略。
		if s.playing != nil && r.trackID ==
			fmt.Sprintf("/org/mpris/MediaPlayer2/track/%d", s.playing.Song.ID) {
			s.seekTo(time.Duration(r.posMicros) * time.Microsecond)
		}
	case loginResult:
		s.handleLogin(r)
	case qrNewResult:
		s.handleQRNew(r)
	case qrTickResult:
		s.handleQRTick(r)
	case qrCheckResult:
		s.handleQRCheck(r)
	case playlistsResult:
		s.reply(r.id, ipc.TPlaylists, ipc.PlaylistsMsg{Playlists: r.playlists, Err: errText(r.err), Offline: r.offline})
	case songsResult:
		s.reply(r.id, ipc.TSongs, ipc.SongsMsg{PlaylistID: r.playlistID, Songs: r.songs, Err: errText(r.err), Offline: r.offline})
	case localInfoResult:
		s.handleLocalInfo(r)
	case rescanResult:
		s.handleRescan(r)
	}
	// 连通性是被动判定的，只在请求结果回到事件循环时才可能变化：变了就补推一次快照，
	// 前端据此重拉页面（离线时失败的在线部分在网络恢复后自动补上）。
	if off := s.client.Offline(); off != s.offline {
		s.offline = off
		s.pushState()
	}
}
