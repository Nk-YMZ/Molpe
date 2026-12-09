package downloader

import (
	"fmt"
	"math"
	"strings"
	"time"

	"molpe/internal/netease"
)

// buildLRC 生成 LRC 文本：先是 ti/ar/al/length 头信息，随后是按时间排序的歌词行。
// withTranslation 为 true 时译文行紧跟在相同时间戳的原文行之后（多数播放器会把
// 两行一起显示）；时间戳对不上原文的译文行丢弃，与界面上的歌词规则一致。
func buildLRC(song netease.Song, orig, trans []netease.LyricLine, withTranslation bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[ti:%s]\n[ar:%s]\n[al:%s]\n", song.Name, song.Artists, song.Album)
	if song.Duration > 0 {
		total := int(song.Duration.Round(time.Second).Seconds())
		fmt.Fprintf(&b, "[length:%02d:%02d]\n", total/60, total%60)
	}
	byTime := make(map[float64][]netease.LyricLine, len(trans))
	for _, t := range trans {
		byTime[t.Time] = append(byTime[t.Time], t)
	}
	for _, l := range orig {
		fmt.Fprintf(&b, "[%s]%s\n", lrcTime(l.Time), l.Text)
		if q := byTime[l.Time]; withTranslation && len(q) > 0 {
			fmt.Fprintf(&b, "[%s]%s\n", lrcTime(l.Time), q[0].Text)
			byTime[l.Time] = q[1:]
		}
	}
	return b.String()
}

// lrcTime 把秒数格式化为 LRC 时间戳 mm:ss.xx（厘秒）。
func lrcTime(sec float64) string {
	cs := int(math.Round(sec * 100))
	return fmt.Sprintf("%02d:%02d.%02d", cs/6000, cs/100%60, cs%100)
}
