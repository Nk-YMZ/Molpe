// Package library 是本地曲库：把配置目录下的子目录当作歌单，从 FLAC 文件读取
// 歌曲信息、时长、歌词与封面，供离线播放。只读文件系统，不访问网络。
//
// 目录列表里每个含 FLAC 文件的子目录是一个歌单，名字取目录名，歌曲按歌名排序；
// 歌曲与歌单的 ID 都由绝对路径哈希得到，与在线 ID 互不相关。
package library

import (
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"molpe/internal/netease"
)

// Library 扫描一组根目录。
type Library struct {
	roots []string
}

// New 创建曲库；roots 为空时没有任何本地歌单。
func New(roots []string) *Library {
	return &Library{roots: roots}
}

// Playlists 返回全部本地歌单：各根目录下的子目录（含 FLAC 文件的），按目录名排序。
// 根目录不存在或无法读取时跳过。
func (l *Library) Playlists() []netease.Playlist {
	var playlists []netease.Playlist
	for _, root := range l.roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(root, e.Name())
			if n := countFLAC(dir); n > 0 {
				playlists = append(playlists, netease.Playlist{
					ID: ID(dir), Name: e.Name(), TrackCount: n, Dir: dir,
				})
			}
		}
	}
	return playlists
}

// Songs 扫描一个本地歌单目录，返回按歌名排序的歌曲（同名的按文件名）；
// 读不出来的文件跳过。歌单里的歌通常来自不同专辑，碟号与音轨号没有排序意义。
func (l *Library) Songs(dir string) ([]netease.Song, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var songs []netease.Song
	for _, e := range entries {
		if e.IsDir() || !isFLAC(e.Name()) {
			continue
		}
		if song, err := ReadSong(filepath.Join(dir, e.Name())); err == nil {
			songs = append(songs, song)
		}
	}
	sort.SliceStable(songs, func(i, j int) bool {
		if a, b := songs[i].Name, songs[j].Name; a != b {
			return a < b
		}
		return songs[i].Path < songs[j].Path
	})
	return songs, nil
}

// ReadSong 读取一个 FLAC 文件的标签与时长，生成歌曲信息。
func ReadSong(path string) (netease.Song, error) {
	blocks, err := readBlocksOf(path, BlockStreamInfo, BlockVorbisComment)
	if err != nil {
		return netease.Song{}, err
	}
	si, _ := findBlock(blocks, BlockStreamInfo)
	info, err := ParseStreamInfo(si.Data)
	if err != nil {
		return netease.Song{}, err
	}
	var fields [][2]string
	if c, ok := findBlock(blocks, BlockVorbisComment); ok {
		fields, _ = ParseComments(c.Data)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	name := Comment(fields, "TITLE")
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	song := netease.Song{
		ID:          ID(abs),
		Name:        name,
		Album:       Comment(fields, "ALBUM"),
		Duration:    info.Duration(),
		TrackNumber: atoi(Comment(fields, "TRACKNUMBER")),
		DiscNumber:  atoi(Comment(fields, "DISCNUMBER")),
		Path:        abs,
	}
	var artists []string
	for _, f := range fields {
		if f[0] == "ARTIST" && f[1] != "" {
			artists = append(artists, f[1])
		}
	}
	song.Artists = strings.Join(artists, "/")
	if date := Comment(fields, "DATE"); len(date) >= 4 {
		if y := atoi(date[:4]); y > 0 {
			song.PublishTime = time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
		}
	}
	return song, nil
}

// ReadLyrics 读取歌曲歌词：优先同名 .lrc 文件，其次是内嵌的 LYRICS 字段；
// 没有歌词时返回 nil。同一时间戳的多行（原文与译文）合并为一行，与在线歌词
// 带翻译时的显示一致。
func ReadLyrics(path string) []netease.LyricLine {
	var text string
	if data, err := os.ReadFile(strings.TrimSuffix(path, filepath.Ext(path)) + ".lrc"); err == nil {
		text = string(data)
	} else if blocks, err := readBlocksOf(path, BlockVorbisComment); err == nil {
		if c, ok := findBlock(blocks, BlockVorbisComment); ok {
			if fields, _ := ParseComments(c.Data); len(fields) > 0 {
				text = Comment(fields, "LYRICS")
			}
		}
	}
	lines := netease.ParseLRC(text)
	merged := lines[:0]
	for _, l := range lines {
		if n := len(merged); n > 0 && merged[n-1].Time == l.Time {
			merged[n-1].Text += " " + l.Text
			continue
		}
		merged = append(merged, l)
	}
	return merged
}

// ReadPicture 读取文件内嵌的封面；没有封面时返回 os.ErrNotExist。
func ReadPicture(path string) (Picture, error) {
	blocks, err := readBlocksOf(path, BlockPicture)
	if err != nil {
		return Picture{}, err
	}
	b, ok := findBlock(blocks, BlockPicture)
	if !ok {
		return Picture{}, os.ErrNotExist
	}
	return ParsePicture(b.Data)
}

// ID 由绝对路径生成稳定的 ID（用作歌曲或歌单的 ID）：只取哈希的高 63 位、最低位
// 置 1，保证非负且非零——MPRIS 的 TrackId 是由 ID 拼出的对象路径，负号在对象路径里不合法。
func ID(path string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(path))
	return int64(h.Sum64()>>1) | 1
}

func isFLAC(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".flac")
}

// countFLAC 统计目录下的 FLAC 文件数；目录不可读时为 0。
func countFLAC(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && isFLAC(e.Name()) {
			n++
		}
	}
	return n
}

// atoi 解析整数标签，允许 "12/15" 这类带总数的写法。
func atoi(s string) int {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "/")
	n, _ := strconv.Atoi(s)
	return n
}
