package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeFLAC 在 dir 下生成一个带标签、封面与 STREAMINFO 的 FLAC 文件（无音频帧）。
func writeFLAC(t *testing.T, dir, name string, samples int64, fields [][2]string, cover bool) string {
	t.Helper()
	var b bytes.Buffer
	b.Write(flacMagic)
	var info [34]byte
	binary.BigEndian.PutUint64(info[10:18], uint64(48000)<<44|1<<41|23<<36|uint64(samples))
	blocks := []Block{{BlockStreamInfo, info[:]}, {BlockVorbisComment, testComments(fields)}}
	if cover {
		var img bytes.Buffer
		png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 2, 2)))
		var p []byte
		p = binary.BigEndian.AppendUint32(p, 3)
		p = append(p, 0, 0, 0, 9)
		p = append(p, "image/png"...)
		p = append(p, 0, 0, 0, 0) // 描述
		p = binary.BigEndian.AppendUint32(p, 2)
		p = binary.BigEndian.AppendUint32(p, 2)
		p = binary.BigEndian.AppendUint32(p, 32)
		p = binary.BigEndian.AppendUint32(p, 0)
		p = appendBE(p, img.Bytes())
		blocks = append(blocks, Block{BlockPicture, p})
	}
	for i, bl := range blocks {
		h := [4]byte{bl.Type, byte(len(bl.Data) >> 16), byte(len(bl.Data) >> 8), byte(len(bl.Data))}
		if i == len(blocks)-1 {
			h[0] |= 0x80
		}
		b.Write(h[:])
		b.Write(bl.Data)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func testComments(fields [][2]string) []byte {
	var b []byte
	b = binary.LittleEndian.AppendUint32(b, 3)
	b = append(b, "ref"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(fields)))
	for _, f := range fields {
		s := f[0] + "=" + f[1]
		b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
		b = append(b, s...)
	}
	return b
}

func appendBE(b []byte, data []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

func TestLibrary(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "本地歌单")
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(filepath.Join(root, "空目录"), 0o755)
	os.WriteFile(filepath.Join(root, "notdir.flac"), nil, 0o644)

	// 音轨号故意与歌名顺序相反：歌单里按歌名排，不按专辑内的音轨号。
	fields := [][2]string{{"title", "第二首"}, {"ARTIST", "甲"}, {"ARTIST", "乙"}, {"ALBUM", "专辑"},
		{"TRACKNUMBER", "1"}, {"DISCNUMBER", "1"}, {"DATE", "2024-01-01"}, {"LYRICS", "[00:01.00]一\n[00:01.00]one\n"}}
	second := writeFLAC(t, dir, "a.flac", 480000, fields, true)
	first := writeFLAC(t, dir, "b.flac", 48000, [][2]string{{"TITLE", "第一首"}, {"TRACKNUMBER", "2"}}, false)
	os.WriteFile(filepath.Join(dir, "b.lrc"), []byte("[00:00.50]零\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "broken.flac"), []byte("fLaCgarbage"), 0o644)

	lib := New([]string{root, filepath.Join(root, "不存在")})
	playlists := lib.Playlists()
	if len(playlists) != 1 || playlists[0].Name != "本地歌单" || playlists[0].TrackCount != 3 || playlists[0].Dir != dir {
		t.Fatalf("歌单扫描不对: %+v", playlists)
	}
	songs, err := lib.Songs(dir)
	if err != nil || len(songs) != 2 {
		t.Fatalf("歌曲扫描应跳过坏文件: %+v err=%v", songs, err)
	}
	// 按歌名排序；缺标题时用文件名；多位艺术家以 / 连接；时长来自 STREAMINFO。
	a, b := songs[0], songs[1]
	if a.Path != first || a.Name != "第一首" || a.Duration != time.Second || a.ID != ID(first) {
		t.Fatalf("第一首不对: %+v", a)
	}
	if b.Path != second || b.Name != "第二首" || b.Artists != "甲/乙" || b.Album != "专辑" ||
		b.DiscNumber != 1 || b.TrackNumber != 1 || b.Duration != 10*time.Second || time.UnixMilli(b.PublishTime).Year() != 2024 {
		t.Fatalf("第二首不对: %+v", b)
	}
	if a.ID == b.ID || a.ID <= 0 || ID("/x") <= 0 || ID("") <= 0 {
		t.Fatal("歌曲 ID 应由路径哈希得到、互不相同且为正数（MPRIS 对象路径不能含负号）")
	}
	// 歌词：.lrc 优先；内嵌歌词同时间戳的原文与译文合并为一行。
	if l := ReadLyrics(first); len(l) != 1 || l[0].Text != "零" {
		t.Fatalf(".lrc 歌词不对: %+v", l)
	}
	if l := ReadLyrics(second); len(l) != 1 || l[0].Text != "一 one" {
		t.Fatalf("内嵌歌词不对: %+v", l)
	}
	// 封面：有则读出，无则 os.ErrNotExist。
	if p, err := ReadPicture(second); err != nil || p.MIME != "image/png" || len(p.Data) == 0 {
		t.Fatalf("封面不对: %+v err=%v", p, err)
	}
	if _, err := ReadPicture(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("无封面应报 ErrNotExist: %v", err)
	}
}
