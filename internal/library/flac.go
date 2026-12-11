// FLAC 文件元数据的读取，仅用标准库。
//
// FLAC 文件 = "fLaC" 标记 + 若干元数据块 + 音频帧。每个块有 4 字节头：首字节最高位
// 是「最后一块」标志、低 7 位是块类型，随后 3 字节是大端的块数据长度。时长在 STREAMINFO
// 块（类型 0），标签写在 VORBIS_COMMENT 块（类型 4），封面写在 PICTURE 块（类型 6）。
// 只读元数据不碰音频帧，所以代价很低。

package library

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// 元数据块类型。
const (
	BlockStreamInfo    = 0
	BlockPadding       = 1
	BlockVorbisComment = 4
	BlockPicture       = 6
)

var flacMagic = []byte("fLaC")

var errNotFLAC = errors.New("不是 FLAC 文件")

// Block 是一个元数据块：类型与数据。按需跳过的块（见 ReadBlocks 的 skip）Data 为空。
type Block struct {
	Type byte
	Data []byte
}

// ReadBlocks 从 r 读取 fLaC 标记与全部元数据块；返回后 r 定位在第一帧音频。
// skip 返回 true 的块不读数据（如扫描目录时跳过体积最大的封面块）：r 可定位时
// 直接跳过，否则读完丢弃。首个块不是 STREAMINFO 时视为无效文件。
func ReadBlocks(r io.Reader, skip func(typ byte) bool) ([]Block, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil || !bytes.Equal(head[:], flacMagic) {
		return nil, errNotFLAC
	}
	if skip == nil {
		skip = func(byte) bool { return false }
	}
	var blocks []Block
	for {
		var h [4]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, fmt.Errorf("读取元数据块头失败: %w", err)
		}
		size := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		b := Block{Type: h[0] & 0x7f}
		if skip(b.Type) {
			if rs, ok := r.(io.ReadSeeker); ok {
				if _, err := rs.Seek(size, io.SeekCurrent); err != nil {
					return nil, fmt.Errorf("跳过元数据块失败: %w", err)
				}
			} else if _, err := io.CopyN(io.Discard, r, size); err != nil {
				return nil, fmt.Errorf("读取元数据块失败: %w", err)
			}
		} else {
			b.Data = make([]byte, size)
			if _, err := io.ReadFull(r, b.Data); err != nil {
				return nil, fmt.Errorf("读取元数据块失败: %w", err)
			}
		}
		blocks = append(blocks, b)
		if h[0]&0x80 != 0 {
			if len(blocks) == 0 || blocks[0].Type != BlockStreamInfo {
				return nil, errors.New("无效的 FLAC 文件：缺少 STREAMINFO 块")
			}
			return blocks, nil
		}
	}
}

// ReadInfo 读取 FLAC 文件的 STREAMINFO（采样率、声道数、位深、总采样数）。
func ReadInfo(path string) (StreamInfo, error) {
	blocks, err := readBlocksOf(path, BlockStreamInfo)
	if err != nil {
		return StreamInfo{}, err
	}
	b, _ := findBlock(blocks, BlockStreamInfo)
	return ParseStreamInfo(b.Data)
}

// ReadTags 读取 FLAC 文件的 Vorbis 评论字段（只读元数据，不读音频）。
func ReadTags(path string) ([][2]string, error) {
	blocks, err := readBlocksOf(path, BlockVorbisComment)
	if err != nil {
		return nil, err
	}
	if c, ok := findBlock(blocks, BlockVorbisComment); ok {
		return ParseComments(c.Data)
	}
	return nil, nil
}

// readBlocksOf 读取文件的元数据块，只要指定类型的块带数据。
func readBlocksOf(path string, want ...byte) ([]Block, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	keep := make(map[byte]bool, len(want))
	for _, t := range want {
		keep[t] = true
	}
	return ReadBlocks(bufio.NewReader(f), func(typ byte) bool { return !keep[typ] })
}

// findBlock 返回指定类型的首个块。
func findBlock(blocks []Block, typ byte) (Block, bool) {
	for _, b := range blocks {
		if b.Type == typ {
			return b, true
		}
	}
	return Block{}, false
}

// ParseComments 解析 VORBIS_COMMENT 块：厂商串之后是字段数与各字段
// （长度均为小端 32 位），字段形如 "NAME=value"。返回字段名统一为大写。
func ParseComments(data []byte) ([][2]string, error) {
	if len(data) < 8 {
		return nil, errors.New("无效的 Vorbis 评论块：过短")
	}
	rest := data[4:] // 跳过厂商串长度
	vendor := int(binary.LittleEndian.Uint32(data))
	if vendor < 0 || vendor > len(rest) {
		return nil, errors.New("无效的 Vorbis 评论块：厂商串长度越界")
	}
	rest = rest[vendor:]
	if len(rest) < 4 {
		return nil, errors.New("无效的 Vorbis 评论块：截断")
	}
	count := int(binary.LittleEndian.Uint32(rest))
	rest = rest[4:]
	var fields [][2]string
	for ; count > 0; count-- {
		if len(rest) < 4 {
			return nil, errors.New("无效的 Vorbis 评论块：截断")
		}
		n := int(binary.LittleEndian.Uint32(rest))
		rest = rest[4:]
		if n < 0 || n > len(rest) {
			return nil, errors.New("无效的 Vorbis 评论块：字段长度越界")
		}
		if k, v, ok := strings.Cut(string(rest[:n]), "="); ok {
			fields = append(fields, [2]string{strings.ToUpper(k), v})
		}
		rest = rest[n:]
	}
	return fields, nil
}

// Comment 返回字段的首个取值，没有时返回空串。
func Comment(fields [][2]string, name string) string {
	for _, f := range fields {
		if f[0] == name {
			return f[1]
		}
	}
	return ""
}

// StreamInfo 是 STREAMINFO 块里的关键参数。
type StreamInfo struct {
	SampleRate    int
	Channels      int
	BitsPerSample int
	TotalSamples  int64
}

// Duration 返回曲目时长。
func (i StreamInfo) Duration() time.Duration {
	if i.SampleRate <= 0 {
		return 0
	}
	return time.Duration(float64(i.TotalSamples) / float64(i.SampleRate) * float64(time.Second))
}

// ParseStreamInfo 解析 STREAMINFO 块（34 字节）：采样率 20 位、声道数减一 3 位、
// 位深减一 5 位、总采样数 36 位，依次打包在第 10~18 字节的大端整数里。
func ParseStreamInfo(data []byte) (StreamInfo, error) {
	if len(data) < 18 {
		return StreamInfo{}, errors.New("无效的 STREAMINFO 块：过短")
	}
	v := binary.BigEndian.Uint64(data[10:18])
	return StreamInfo{
		SampleRate:    int(v >> 44),
		Channels:      int(v>>41)&0x7 + 1,
		BitsPerSample: int(v>>36)&0x1f + 1,
		TotalSamples:  int64(v & 0xFFFFFFFFF),
	}, nil
}

// Picture 是 PICTURE 块里的封面。
type Picture struct {
	MIME string
	Data []byte
}

// ParsePicture 解析 PICTURE 块：类型、MIME、描述、宽高色深色彩数、图片数据，
// 定长字段均为大端。
func ParsePicture(data []byte) (Picture, error) {
	be := func() (int, error) {
		if len(data) < 4 {
			return 0, errors.New("无效的 PICTURE 块：截断")
		}
		v := int(binary.BigEndian.Uint32(data))
		data = data[4:]
		return v, nil
	}
	raw := func() ([]byte, error) {
		n, err := be()
		if err != nil || n > len(data) {
			return nil, errors.New("无效的 PICTURE 块：截断")
		}
		s := data[:n]
		data = data[n:]
		return s, nil
	}
	if _, err := be(); err != nil { // 图片类型
		return Picture{}, err
	}
	mime, err := raw()
	if err != nil {
		return Picture{}, err
	}
	if _, err = raw(); err != nil { // 描述
		return Picture{}, err
	}
	for range 4 { // 宽、高、色深、色彩数
		if _, err = be(); err != nil {
			return Picture{}, err
		}
	}
	img, err := raw()
	if err != nil {
		return Picture{}, err
	}
	return Picture{MIME: string(mime), Data: img}, nil
}
