package downloader

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"molpe/internal/library"
	"molpe/internal/netease"
)

// songIDTag 是写进文件的 Vorbis 评论字段名，记录网易云歌曲 ID，
// 用于识别目录里已经下载过的歌曲。
const songIDTag = "NETEASE_SONG_ID"

// nameReplacements 把文件名里跨平台不合法的字符换成对应的全角字符，保留可读性。
var nameReplacements = strings.NewReplacer(
	"/", "／", "\\", "＼", ":", "：", "*", "＊", "?", "？",
	"\"", "＂", "<", "＜", ">", "＞", "|", "｜",
)

// maxNameBytes 是单个文件或目录名的字节上限（常见文件系统上限 255，
// 留出余量给重名后缀与扩展名）。
const maxNameBytes = 200

// SanitizeName 清洗文件或目录名：替换跨平台非法字符、去掉控制字符与
// 两端空白以及末尾的点，并按字符边界截断到 maxNameBytes。
func SanitizeName(s string) string {
	s = nameReplacements.Replace(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	for len(s) > maxNameBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		s = strings.TrimRight(s[:len(s)-size], ". ")
	}
	if s == "" {
		return "_"
	}
	return s
}

// songFileName 由歌曲信息生成文件名（不含目录）："歌名 - 艺术家1, 艺术家2.flac"。
func songFileName(song netease.Song) string {
	name := song.Name
	if artists := strings.ReplaceAll(song.Artists, "/", ", "); artists != "" {
		name += " - " + artists
	}
	if strings.Trim(name, " -") == "" {
		name = "song_" + strconv.FormatInt(song.ID, 10)
	}
	return SanitizeName(name) + ".flac"
}

// ExistingSongs 扫描 dir 下的 FLAC 文件，按内嵌的歌曲 ID 建立「歌曲 ID → 文件名」
// 索引；读不出标签的文件忽略。目录不存在或没有可识别的文件时返回空索引。
func ExistingSongs(dir string) map[int64]string {
	index := make(map[int64]string)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return index
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".flac") {
			continue
		}
		fields, err := library.ReadTags(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		id, err := strconv.ParseInt(library.Comment(fields, songIDTag), 10, 64)
		if err != nil {
			continue
		}
		index[id] = e.Name()
	}
	return index
}

// availablePath 返回 dir 下不与现有文件冲突的路径；重名时在主名后加 " (2)"、" (3)"……
func availablePath(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	path := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path
		}
		path = filepath.Join(dir, base+" ("+strconv.Itoa(i)+")"+ext)
	}
}
