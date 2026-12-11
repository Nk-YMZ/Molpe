package downloader

// FLAC 文件元数据的写入，仅用标准库。块结构见 internal/library（读取侧）。
//
// 改写元数据不需要碰音频帧：保留 STREAMINFO、SEEKTABLE 等原有块，去掉原有的标签、
// 封面与填充块，换成新的 VORBIS_COMMENT（类型 4）与 PICTURE（类型 6），再原样拷贝音频帧。
// SEEKTABLE 的偏移相对第一帧音频，块长度的变化不影响它。

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"

	"molpe/internal/library"
)

// paddingSize 是写标签时在文件头预留的填充字节数，让日后的标签编辑器改标签时
// 可以就地覆盖而不必重写整个文件。
const paddingSize = 8 << 10

// buildVorbisComment 生成 VORBIS_COMMENT 块数据：厂商串（小端 32 位长度 + UTF-8）
// 之后是字段数与各字段 "NAME=value"，长度均为小端 32 位。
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
	blocks, err := library.ReadBlocks(src, nil)
	if err != nil {
		return err
	}
	vendor := "molpe"
	out := make([]library.Block, 0, len(blocks)+2)
	for _, b := range blocks {
		switch b.Type {
		case library.BlockVorbisComment:
			if n := int(binary.LittleEndian.Uint32(b.Data)); len(b.Data) >= 4 && n >= 0 && n <= len(b.Data)-4 {
				vendor = string(b.Data[4 : 4+n])
			}
		case library.BlockPicture, library.BlockPadding:
		default:
			out = append(out, b)
		}
	}
	out = append(out, library.Block{Type: library.BlockVorbisComment, Data: buildVorbisComment(vendor, fields)})
	if len(cover) > 0 {
		out = append(out, library.Block{Type: library.BlockPicture, Data: buildPicture(coverMIME, cover)})
	}
	out = append(out, library.Block{Type: library.BlockPadding, Data: make([]byte, paddingSize)})

	if _, err := dst.Write([]byte("fLaC")); err != nil {
		return err
	}
	for i, b := range out {
		if len(b.Data) >= 1<<24 {
			return fmt.Errorf("元数据块（类型 %d）超过长度上限", b.Type)
		}
		h := [4]byte{b.Type, byte(len(b.Data) >> 16), byte(len(b.Data) >> 8), byte(len(b.Data))}
		if i == len(out)-1 {
			h[0] |= 0x80
		}
		if _, err := dst.Write(h[:]); err != nil {
			return err
		}
		if _, err := dst.Write(b.Data); err != nil {
			return err
		}
	}
	_, err = io.Copy(dst, src)
	return err
}
