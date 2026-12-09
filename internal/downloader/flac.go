package downloader

// FLAC 文件元数据的读写，仅用标准库。
//
// FLAC 文件 = "fLaC" 标记 + 若干元数据块 + 音频帧。每个块有 4 字节头：首字节最高位
// 是「最后一块」标志、低 7 位是块类型，随后 3 字节是大端的块数据长度。标签写在
// VORBIS_COMMENT 块（类型 4），封面写在 PICTURE 块（类型 6）。改写元数据不需要
// 碰音频帧：STREAMINFO、SEEKTABLE 等其余块原样保留即可（SEEKTABLE 的偏移相对
// 第一帧音频，块长度的变化不影响它）。

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strings"
)

var flacMagic = []byte("fLaC")

// 元数据块类型。
const (
	blockStreamInfo    = 0
	blockPadding       = 1
	blockVorbisComment = 4
	blockPicture       = 6
)

// paddingSize 是写标签时在文件头预留的填充字节数，让日后的标签编辑器改标签时
// 可以就地覆盖而不必重写整个文件。
const paddingSize = 8 << 10

var errNotFLAC = errors.New("不是 FLAC 文件")

// metaBlock 是一个元数据块：类型与原始数据。
type metaBlock struct {
	typ  byte
	data []byte
}

// readMetaBlocks 从 r 读取 fLaC 标记与全部元数据块；返回后 r 定位在第一帧音频。
func readMetaBlocks(r io.Reader) ([]metaBlock, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil || !bytes.Equal(head[:], flacMagic) {
		return nil, errNotFLAC
	}
	var blocks []metaBlock
	for {
		var h [4]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, fmt.Errorf("读取元数据块头失败: %w", err)
		}
		data := make([]byte, int(h[1])<<16|int(h[2])<<8|int(h[3]))
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, fmt.Errorf("读取元数据块失败: %w", err)
		}
		blocks = append(blocks, metaBlock{typ: h[0] & 0x7f, data: data})
		if h[0]&0x80 != 0 {
			return blocks, nil
		}
	}
}

// readTags 读取 FLAC 文件的 Vorbis 评论字段（只读元数据，不读音频）。
func readTags(path string) ([][2]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	blocks, err := readMetaBlocks(bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	for _, b := range blocks {
		if b.typ == blockVorbisComment {
			return parseVorbisComment(b.data)
		}
	}
	return nil, nil
}

// tagValue 返回字段的首个取值，没有时返回空串。
func tagValue(fields [][2]string, name string) string {
	for _, f := range fields {
		if f[0] == name {
			return f[1]
		}
	}
	return ""
}

// parseVorbisComment 解析 VORBIS_COMMENT 块：厂商串之后是字段数与各字段
// （长度均为小端 32 位），字段形如 "NAME=value"。返回字段名统一为大写。
func parseVorbisComment(data []byte) ([][2]string, error) {
	if len(data) < 8 {
		return nil, errors.New("Vorbis 评论块过短")
	}
	rest := data[4:] // 跳过厂商串长度
	vendor := int(binary.LittleEndian.Uint32(data))
	if vendor < 0 || vendor > len(rest) {
		return nil, errors.New("Vorbis 评论块厂商串长度越界")
	}
	rest = rest[vendor:]
	if len(rest) < 4 {
		return nil, errors.New("Vorbis 评论块截断")
	}
	count := int(binary.LittleEndian.Uint32(rest))
	rest = rest[4:]
	var fields [][2]string
	for ; count > 0; count-- {
		if len(rest) < 4 {
			return nil, errors.New("Vorbis 评论块截断")
		}
		n := int(binary.LittleEndian.Uint32(rest))
		rest = rest[4:]
		if n < 0 || n > len(rest) {
			return nil, errors.New("Vorbis 评论块字段长度越界")
		}
		if k, v, ok := strings.Cut(string(rest[:n]), "="); ok {
			fields = append(fields, [2]string{strings.ToUpper(k), v})
		}
		rest = rest[n:]
	}
	return fields, nil
}

// buildVorbisComment 生成 VORBIS_COMMENT 块数据。
func buildVorbisComment(vendor string, fields [][2]string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	b = append(b, vendor...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(fields)))
	for _, f := range fields {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(f[0])+len(f[1])+1))
		b = append(b, f[0]+"="+f[1]...)
	}
	return b
}

// buildPicture 生成 PICTURE 块数据：正面封面（类型 3），各字段大端。
// 宽高从图片内容读出，读不出时填 0（表示未知）。
func buildPicture(mime string, img []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, 3)
	b = appendBEString(b, mime)
	b = appendBEString(b, "")
	width, height, depth := 0, 0, 24
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(img)); err == nil {
		width, height = cfg.Width, cfg.Height
		if mime == "image/png" {
			depth = 32
		}
	}
	b = binary.BigEndian.AppendUint32(b, uint32(width))
	b = binary.BigEndian.AppendUint32(b, uint32(height))
	b = binary.BigEndian.AppendUint32(b, uint32(depth))
	b = binary.BigEndian.AppendUint32(b, 0) // 非索引色
	return appendBEBytes(b, img)
}

func appendBEString(b []byte, s string) []byte {
	return appendBEBytes(b, []byte(s))
}

func appendBEBytes(b []byte, data []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// writeTagged 从 src 读入一个完整 FLAC 文件，去掉原有的标签、封面与填充块，
// 换成给定的字段与封面后写到 dst；STREAMINFO、SEEKTABLE 等其余块与音频帧
// 原样拷贝。厂商串沿用原文件的，没有则用 "molpe"。
func writeTagged(dst io.Writer, src io.Reader, fields [][2]string, cover []byte, coverMIME string) error {
	blocks, err := readMetaBlocks(src)
	if err != nil {
		return err
	}
	if len(blocks) == 0 || blocks[0].typ != blockStreamInfo {
		return errors.New("FLAC 文件缺少 STREAMINFO 块")
	}
	vendor := "molpe"
	out := make([]metaBlock, 0, len(blocks)+2)
	for _, b := range blocks {
		switch b.typ {
		case blockVorbisComment:
			if len(b.data) >= 4 {
				if n := int(binary.LittleEndian.Uint32(b.data)); n >= 0 && n <= len(b.data)-4 {
					vendor = string(b.data[4 : 4+n])
				}
			}
		case blockPicture, blockPadding:
		default:
			out = append(out, b)
		}
	}
	out = append(out, metaBlock{blockVorbisComment, buildVorbisComment(vendor, fields)})
	if len(cover) > 0 {
		out = append(out, metaBlock{blockPicture, buildPicture(coverMIME, cover)})
	}
	out = append(out, metaBlock{blockPadding, make([]byte, paddingSize)})

	if _, err := dst.Write(flacMagic); err != nil {
		return err
	}
	for i, b := range out {
		if len(b.data) >= 1<<24 {
			return fmt.Errorf("元数据块（类型 %d）超过长度上限", b.typ)
		}
		h := [4]byte{b.typ, byte(len(b.data) >> 16), byte(len(b.data) >> 8), byte(len(b.data))}
		if i == len(out)-1 {
			h[0] |= 0x80
		}
		if _, err := dst.Write(h[:]); err != nil {
			return err
		}
		if _, err := dst.Write(b.data); err != nil {
			return err
		}
	}
	_, err = io.Copy(dst, src)
	return err
}
