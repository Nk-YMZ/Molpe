// Package ipc 定义 TUI 前端与播放守护进程（molpe daemon）之间的通信协议。
//
// 传输为 unix socket 上的 JSON Lines：每行一个 Message。客户端→服务端为
// 命令与数据请求（请求带 ID，响应以相同 ID 配对）；服务端→客户端为事件推送
// （状态快照、提示、歌词）与请求响应。播放位置等连续变化的量不周期推送，
// 由前端依据快照中的位置锚点本地外推。
package ipc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"molpe/internal/netease"
	"molpe/internal/queue"
)

// Type 是消息类型。
type Type string

// 服务端→客户端。
const (
	TState     Type = "state"     // 全量状态快照（State），任何变化时推送
	TBusy      Type = "busy"      // 已有前端连接，拒绝新连接
	TNote      Type = "note"      // 操作提示（Note）
	TLyrics    Type = "lyrics"    // 当前曲目歌词（LyricsMsg）
	TPlaylists Type = "playlists" // 歌单列表响应（PlaylistsMsg）
	TSongs     Type = "songs"     // 歌单歌曲响应（SongsMsg）
	// TPlaylistChanged 本地歌单内容变化（PlaylistChangedMsg）：目录重新扫描后队列里的
	// 歌单已更新，正在显示该歌单的页面应重拉列表。
	TPlaylistChanged Type = "playlist_changed"
)

// 客户端→服务端。
const (
	TGetPlaylists Type = "get_playlists" // 拉取歌单列表（无载荷）
	TGetSongs     Type = "get_songs"     // 拉取歌单歌曲（GetSongsCmd）
	TPlaySong     Type = "play_song"     // 点歌（PlaySongCmd）
	TPlayNext     Type = "play_next"     // 加入下一首播放（PlayNextCmd）
	TToggle       Type = "toggle"        // 播放/暂停
	TNext         Type = "next"          // 下一首
	TPrev         Type = "prev"          // 上一首
	TCycleMode    Type = "cycle_mode"    // 循环切换播放模式
	TVolumeDelta  Type = "volume_delta"  // 调整音量（VolumeCmd）
	TSeek         Type = "seek"          // 相对跳转播放位置（SeekCmd）
	TRemove       Type = "remove"        // 从队列删除条目（RemoveCmd）
	TRefresh      Type = "refresh"       // 全局刷新：后端重新对齐所有状态（无载荷）
	TSetTheme     Type = "set_theme"     // 同步主题选择（ThemeCmd）
	TSetQuality   Type = "set_quality"   // 切换音质偏好（QualityCmd）
	TLoginStart   Type = "login_start"   // 进入登录页：创建二维码会话（无载荷）
	TLoginCancel  Type = "login_cancel"  // 离开登录页：取消二维码会话并停止轮询（无载荷）
	TShutdown     Type = "shutdown"      // 完全退出：停止播放并结束后端
)

// Message 是线上消息信封。ID 仅在请求/响应配对时使用，事件推送为 0。
type Message struct {
	ID   int             `json:"id,omitempty"`
	Type Type            `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Playing 是当前曲目及其实际音质。Level 为接口返回的等级（接口层固定完整的
// PC 客户端档案后与实际文件一致），界面以此为准；Codec 等为 mpv 的解码参数，
// 仅供界面展示与人工核对，不参与音质判断。
type Playing struct {
	Song         netease.Song `json:"song"`
	Level        string       `json:"level"` // EAPI 返回值
	Codec        string       `json:"codec,omitempty"`
	SampleFormat string       `json:"sample_format,omitempty"`
	SampleRate   int          `json:"sample_rate,omitempty"`
}

// QRStatus 是进行中的二维码登录会话状态；Code 为网易云状态码
// （800 过期 / 801 等待 / 802 待确认 / 803 成功）。
type QRStatus struct {
	URL  string `json:"url"`
	Code int    `json:"code"`
}

// State 是服务端播放状态的全量快照，hello 握手与每次变化时推送。
type State struct {
	Checked          bool             `json:"checked"`           // 登录态是否已确认（未确认时前端显示检查中）
	Account          *netease.Account `json:"account,omitempty"` // 当前登录账号，未登录为 nil
	QR               *QRStatus        `json:"qr,omitempty"`      // 进行中的二维码会话，无为 nil
	Playing          *Playing         `json:"playing,omitempty"`
	Paused           bool             `json:"paused"`
	Pos              float64          `json:"pos"`                         // 推送时刻的播放位置锚点（秒），前端据此本地外推
	GapLeft          float64          `json:"gap_left,omitempty"`          // 歌曲间隔剩余秒数，>0 表示间隔中（下一首待播）
	NetRetry         bool             `json:"net_retry,omitempty"`         // 播放失败，等待网络恢复自动重试中
	Offline          bool             `json:"offline,omitempty"`           // 最近一次接口请求传输失败（断网或网易云不可达）；被动判定，r 是唯一探测
	Loading          bool             `json:"loading,omitempty"`           // 播放地址拉取中（无音频出声，位置冻结）
	Volume           int              `json:"volume"`                      // 音量百分比（0-100）
	Quality          string           `json:"quality"`                     // 配置的音质偏好
	QualitySelection bool             `json:"quality_selection,omitempty"` // 后端支持运行时音质选择
	Queue            queue.State      `json:"queue"`                       // 队列快照（含模式）
}

// Note 是服务端发给前端的一次性提示；Err 为 true 时按错误展示。
type Note struct {
	Text string `json:"text"`
	Err  bool   `json:"err,omitempty"`
}

// LyricsMsg 是歌词推送；SongID 用于前端丢弃切歌后的过期结果。
type LyricsMsg struct {
	SongID int64               `json:"song_id"`
	Lines  []netease.LyricLine `json:"lines"`
	Err    string              `json:"err,omitempty"`
}

// PlaylistsMsg 是歌单列表响应：Playlists 为在线歌单（已登录时）与本地歌单（Dir 非空），
// Err 是在线部分失败的原因（未登录或网络错误）；本地歌单不受影响。
// Offline 表示失败是传输层的（与 Err 同时出现时前端据此给出「网络不可用」而非原始错误）。
type PlaylistsMsg struct {
	Playlists []netease.Playlist `json:"playlists"`
	Err       string             `json:"err,omitempty"`
	Offline   bool               `json:"offline,omitempty"`
}

// SongsMsg 是歌单歌曲响应；PlaylistID 用于前端丢弃过期响应，Offline 同 PlaylistsMsg。
type SongsMsg struct {
	PlaylistID int64          `json:"playlist_id"`
	Songs      []netease.Song `json:"songs"`
	Err        string         `json:"err,omitempty"`
	Offline    bool           `json:"offline,omitempty"`
}

// PlaylistChangedMsg 通知某个本地歌单的目录已重新扫描、队列里的歌单已随之更新。
type PlaylistChangedMsg struct {
	PlaylistID int64 `json:"playlist_id"`
}

// PlaySongCmd 点歌：Playlist 为该曲所在歌单的身份，Songs 为其完整曲目。服务端据以
// 重置队列歌单并记住歌单身份——它随队列快照持久化，重启后前端据此直接回到该歌单
// （同一首歌可能在多个歌单里，不能靠歌曲反查）。
type PlaySongCmd struct {
	Playlist netease.Playlist `json:"playlist"`
	Songs    []netease.Song   `json:"songs"`
	Song     netease.Song     `json:"song"`
}

// PlayNextCmd 将歌曲加入下一首播放队列。
type PlayNextCmd struct {
	Song netease.Song `json:"song"`
}

// VolumeCmd 按步进调整音量。
type VolumeCmd struct {
	Delta int `json:"delta"`
}

// SeekCmd 相对跳转播放位置；OffsetMs 为正负毫秒偏移，
// 后端钳制在曲目时长范围内（越过开头从头播放，不切换曲目）。
type SeekCmd struct {
	OffsetMs int64 `json:"offset_ms"`
}

// Remove 的删除区域。
const (
	SectionHistory  = "history"  // 历史记录
	SectionNextUp   = "nextup"   // 下一首播放队列
	SectionPlaylist = "playlist" // 歌单后续
	SectionCurrent  = "current"  // 当前播放曲目
)

// RemoveCmd 删除队列条目；Index 为条目在对应区域内的下标（current 忽略）。
type RemoveCmd struct {
	Section string `json:"section"`
	Index   int    `json:"index"`
}

// GetSongsCmd 拉取指定歌单的歌曲：在线歌单按 ID 请求接口，本地歌单（Dir 非空）扫描目录。
type GetSongsCmd struct {
	Playlist netease.Playlist `json:"playlist"`
}

// ThemeCmd 同步前端选择的主题名（由后端随配置统一落盘）。
type ThemeCmd struct {
	Name string `json:"name"`
}

// QualityCmd 由后端校验并持久化音质偏好，重新加载当前歌曲。
type QualityCmd struct {
	Quality string `json:"quality"`
}

// Encode 将消息以 JSON Lines 写入 w。
func Encode(w io.Writer, m Message) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("序列化消息失败: %w", err)
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("写入消息失败: %w", err)
	}
	return nil
}

// Decode 从 r 读取一条 JSON Lines 消息。
func Decode(r *bufio.Reader) (Message, error) {
	var m Message
	line, err := r.ReadBytes('\n')
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return m, fmt.Errorf("解析消息失败: %w", err)
	}
	return m, nil
}

// NewMessage 构造带载荷的消息；载荷为 nil 时省略 Data。
func NewMessage(id int, t Type, payload any) Message {
	m := Message{ID: id, Type: t}
	if payload != nil {
		// 协议类型均为已知可序列化结构，失败属于编程错误，静默省略即可。
		m.Data, _ = json.Marshal(payload)
	}
	return m
}

// DecodeData 将消息载荷解析到 v；无载荷时返回 nil。
func (m Message) DecodeData(v any) error {
	if len(m.Data) == 0 {
		return nil
	}
	return json.Unmarshal(m.Data, v)
}

// SocketPath 返回前后端通信的 unix socket 路径；
// 优先使用 XDG_RUNTIME_DIR（随登录会话清理），缺失时回退到 cacheDir。
func SocketPath(cacheDir string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = cacheDir
	}
	return filepath.Join(dir, "molpe", "ipc.sock")
}
