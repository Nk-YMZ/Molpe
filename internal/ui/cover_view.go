// 封面与终端图片的渲染：色块字符画（每格用象限字符表达 2×2 像素结构，
// 双颜色拟合）与 Kitty 图片协议的 Unicode 占位符。

package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/charmbracelet/x/ansi/kitty"
)

// 每格从 2×2 采样中选择误差最小的双颜色象限组合。
// 位顺序为左上、右上、左下、右下；互补的掩码交换前景和背景即可表示。
var coverQuadrants = [16]string{" ", "▘", "▝", "▀", "▖", "▌", "▞", "▛", "▗", "▚", "▐", "▜", "▄", "▙", "▟", "█"}

func fitCoverCell(pixels [4]color.RGBA) (foreground, background color.RGBA, glyph string) {
	bestError := int(^uint(0) >> 1)

	for _, mask := range [...]int{3, 1, 2, 4, 5, 6, 7} {
		var sums [2][3]int
		var counts [2]int
		for i, pixel := range pixels {
			group := (mask >> i) & 1
			sums[group][0] += int(pixel.R)
			sums[group][1] += int(pixel.G)
			sums[group][2] += int(pixel.B)
			counts[group]++
		}
		var colors [2]color.RGBA
		for group := range colors {
			colors[group] = color.RGBA{
				R: uint8((sums[group][0] + counts[group]/2) / counts[group]),
				G: uint8((sums[group][1] + counts[group]/2) / counts[group]),
				B: uint8((sums[group][2] + counts[group]/2) / counts[group]),
				A: 255,
			}
		}
		errorSum := 0
		for i, pixel := range pixels {
			candidate := colors[(mask>>i)&1]
			red, green, blue := int(pixel.R)-int(candidate.R), int(pixel.G)-int(candidate.G), int(pixel.B)-int(candidate.B)
			errorSum += red*red + green*green + blue*blue
		}
		if errorSum < bestError {
			bestError = errorSum
			foreground, background, glyph = colors[1], colors[0], coverQuadrants[mask]
		}
	}
	return
}

// renderCoverImage 用象限字符在每格内表达 2×2 图像结构。
// 结果在交互层缓存，歌词或进度刷新不会重新转换封面。
func renderCoverImage(img image.Image, width, height int, background color.Color) string {
	if img == nil || img.Bounds().Empty() || width < 1 || height < 1 {
		return ""
	}
	pixels := resizeCover(img, img.Bounds(), width*2, height*2)
	br, bg, bb, _ := background.RGBA()
	blend := func(p color.RGBA) color.RGBA {
		alpha := uint32(255 - p.A)
		return color.RGBA{uint8(uint32(p.R) + (br>>8)*alpha/255), uint8(uint32(p.G) + (bg>>8)*alpha/255), uint8(uint32(p.B) + (bb>>8)*alpha/255), 255}
	}
	var out strings.Builder
	for y := range height {
		for x := range width {
			cell := [4]color.RGBA{
				blend(pixels.RGBAAt(x*2, y*2)),
				blend(pixels.RGBAAt(x*2+1, y*2)),
				blend(pixels.RGBAAt(x*2, y*2+1)),
				blend(pixels.RGBAAt(x*2+1, y*2+1)),
			}
			foreground, background, glyph := fitCoverCell(cell)
			fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s", foreground.R, foreground.G, foreground.B, background.R, background.G, background.B, glyph)
		}
		out.WriteString("\x1b[0m")
		if y < height-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// renderGraphicsPlaceholder 由正常字符布局定位图片，重绘、弹窗和滚动均沿用同一屏幕模型。
func renderGraphicsPlaceholder(id, width, height int) string {
	var out strings.Builder
	for row := range height {
		fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm", (id>>16)&255, (id>>8)&255, id&255)
		for column := range width {
			out.WriteRune(kitty.Placeholder)
			out.WriteRune(kitty.Diacritic(row))
			out.WriteRune(kitty.Diacritic(column))
			out.WriteRune(kitty.Diacritic(id >> 24))
		}
		out.WriteString("\x1b[39m")
		if row < height-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}
