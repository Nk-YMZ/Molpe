package downloader

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"molpe/internal/library"
	"molpe/internal/netease"
)

// buildFLAC 拼一个最小 FLAC 字节流：STREAMINFO + 给定 Vorbis 评论 + 填充 + 假音频帧。
func buildFLAC(vendor string, fields [][2]string) []byte {
	var b bytes.Buffer
	b.Write([]byte("fLaC"))
	blocks := []library.Block{
		{Type: library.BlockStreamInfo, Data: make([]byte, 34)},
		{Type: library.BlockVorbisComment, Data: buildVorbisComment(vendor, fields)},
		{Type: library.BlockPadding, Data: make([]byte, 100)},
	}
	for i, bl := range blocks {
		h := [4]byte{bl.Type, byte(len(bl.Data) >> 16), byte(len(bl.Data) >> 8), byte(len(bl.Data))}
		if i == len(blocks)-1 {
			h[0] |= 0x80
		}
		b.Write(h[:])
		b.Write(bl.Data)
	}
	b.WriteString("FRAMES")
	return b.Bytes()
}

// beFields 按 PICTURE 块的字段顺序读出各定长字段（类型、MIME 长度、描述长度、宽、高、色深、色彩数、数据长度）。
func pictureFields(p []byte) (typ, mimeLen, descLen, w, h, depth, colors, dataLen int) {
	be := func(i int) int { return int(binary.BigEndian.Uint32(p[i : i+4])) }
	typ, mimeLen = be(0), be(4)
	descLen = be(8 + mimeLen)
	i := 12 + mimeLen + descLen
	w, h, depth, colors, dataLen = be(i), be(i+4), be(i+8), be(i+12), be(i+16)
	return
}

func TestWriteTagged(t *testing.T) {
	src := buildFLAC("reference libFLAC 1.3.2", [][2]string{{"TITLE", "旧标题"}, {"artist", "旧艺术家"}})
	var img bytes.Buffer
	png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 3, 2)))
	fields := [][2]string{{"TITLE", "歌名"}, {"ARTIST", "A"}, {"ARTIST", "B"}, {"LYRICS", "[00:01.00]你好"}, {songIDTag, "42"}}

	var out bytes.Buffer
	if err := writeTagged(&out, bytes.NewReader(src), fields, img.Bytes(), "image/png"); err != nil {
		t.Fatal(err)
	}
	// 末块标志正确时，读完元数据后剩下的应正好是音频帧。
	r := bytes.NewReader(out.Bytes())
	blocks, err := library.ReadBlocks(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rest, _ := io.ReadAll(r); string(rest) != "FRAMES" {
		t.Fatalf("音频帧应原样保留: %q", rest)
	}
	var types []byte
	for _, b := range blocks {
		types = append(types, b.Type)
	}
	if !bytes.Equal(types, []byte{library.BlockStreamInfo, library.BlockVorbisComment, library.BlockPicture, library.BlockPadding}) {
		t.Fatalf("块序列不对: %v", types)
	}
	// 旧标签被替换、厂商串沿用、多位艺术家各一条。
	got, err := library.ParseComments(blocks[1].Data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(fields) || library.Comment(got, "TITLE") != "歌名" || library.Comment(got, "ARTIST") != "A" || got[2][1] != "B" {
		t.Fatalf("标签不对: %v", got)
	}
	if !bytes.Contains(blocks[1].Data, []byte("reference libFLAC 1.3.2")) {
		t.Fatalf("厂商串应沿用原文件: %q", blocks[1].Data[:30])
	}
	typ, mimeLen, _, w, h, depth, colors, dataLen := pictureFields(blocks[2].Data)
	if typ != 3 || string(blocks[2].Data[8:8+mimeLen]) != "image/png" || w != 3 || h != 2 || depth != 32 || colors != 0 || dataLen != img.Len() {
		t.Fatalf("封面块不对: 类型 %d mime %q %d×%d 色深 %d 色彩数 %d 数据 %d/%d", typ, blocks[2].Data[8:8+mimeLen], w, h, depth, colors, dataLen, img.Len())
	}

	// 落盘后 ExistingSongs 能按内嵌歌曲 ID 建索引；没有歌曲 ID 的文件不入索引。
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "x.flac"), out.Bytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "y.flac"), src, 0o644)
	if idx := ExistingSongs(dir); len(idx) != 1 || idx[42] != "x.flac" {
		t.Fatalf("已有歌曲索引不对: %v", idx)
	}
	if _, err := library.ReadBlocks(bytes.NewReader([]byte("RIFF....")), nil); err == nil {
		t.Fatal("非 FLAC 应报错")
	}
	if _, err := library.ParseComments([]byte{1, 0, 0, 0}); err == nil {
		t.Fatal("截断的评论块应报错")
	}
	// 没有封面时不写 PICTURE 块，也没有填充以外的多余块。
	out.Reset()
	if err := writeTagged(&out, bytes.NewReader(src), fields, nil, ""); err != nil {
		t.Fatal(err)
	}
	if blocks, _ = library.ReadBlocks(bytes.NewReader(out.Bytes()), nil); len(blocks) != 3 || blocks[2].Type != library.BlockPadding {
		t.Fatalf("无封面时的块序列不对: %d 块", len(blocks))
	}
}

func TestNamingAndLRC(t *testing.T) {
	if got := SanitizeName(" a/b:c*?\"<>|\\.mp3 \x01"); got != "a／b：c＊？＂＜＞｜＼.mp3" {
		t.Fatalf("文件名清洗不对: %q", got)
	}
	if got := SanitizeName(strings.Repeat("长", 100)); len(got) > maxNameBytes || !strings.HasSuffix(got, "长") {
		t.Fatalf("应按字符边界截断: %d 字节", len(got))
	}
	song := netease.Song{ID: 7, Name: "歌", Artists: "甲/乙", Album: "专辑", Duration: 83 * time.Second}
	if got := songFileName(song); got != "歌 - 甲, 乙.flac" {
		t.Fatalf("文件名不对: %q", got)
	}
	lrc := buildLRC(song,
		[]netease.LyricLine{{Time: 1.234, Text: "一"}, {Time: 62.5, Text: "二"}},
		[]netease.LyricLine{{Time: 62.5, Text: "二译"}, {Time: 9, Text: "多余"}}, true)
	want := "[ti:歌]\n[ar:甲/乙]\n[al:专辑]\n[length:01:23]\n[00:01.23]一\n[01:02.50]二\n[01:02.50]二译\n"
	if lrc != want {
		t.Fatalf("LRC 不对:\n%s", lrc)
	}
	if got := buildLRC(song, []netease.LyricLine{{Time: 1, Text: "一"}}, nil, false); !strings.HasSuffix(got, "[00:01.00]一\n") {
		t.Fatalf("仅原文模式不对:\n%s", got)
	}
}
