package netease

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// LyricLine 是一句带时间戳的歌词。
type LyricLine struct {
	Time float64 // 出现时间（秒）
	Text string
}

// Lyrics 获取歌曲歌词。includeTranslation 为 true 时，翻译按相同时间戳
// 合并到对应歌词行之后（“原文 译文”）；时间戳对不上的翻译行直接丢弃。
func (c *Client) Lyrics(id int64, includeTranslation bool) ([]LyricLine, error) {
	orig, trans, err := c.LyricLines(id)
	if err != nil {
		return nil, err
	}
	if includeTranslation {
		mergeTranslation(orig, trans)
	}
	return orig, nil
}

// LyricLines 获取歌曲歌词的原文行与译词行，各自按时间排序、互不合并
// （没有译文时 trans 为空），供需要分开处理两者的场合（如导出歌词文件）。
func (c *Client) LyricLines(id int64) (orig, trans []LyricLine, err error) {
	op := fmt.Sprintf("获取歌曲 %d 歌词", id)
	code, body, err := c.call(op, "/api/song/lyric", map[string]any{
		"id": id, "lv": -1, "kv": -1, "tv": -1, "rv": -1, "_nmclfl": 1,
	})
	if err != nil {
		return nil, nil, err
	}
	if code != 200 {
		return nil, nil, requestError(op, code, body)
	}
	var resp struct {
		LRC struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		TLyric struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, nil, fmt.Errorf("解析歌曲 %d 歌词失败: %w", id, err)
	}
	return ParseLRC(resp.LRC.Lyric), ParseLRC(resp.TLyric.Lyric), nil
}

// lrcTimeRE 匹配 LRC 时间戳，如 [01:23.45]。
var lrcTimeRE = regexp.MustCompile(`\[(\d+):(\d+(?:\.\d+)?)\]`)

// ParseLRC 解析 LRC 文本（导出供本地歌词文件复用）为按时间排序的歌词行；跳过元数据标签与空文本行。
func ParseLRC(lrc string) []LyricLine {
	var lines []LyricLine
	for _, raw := range strings.Split(lrc, "\n") {
		matches := lrcTimeRE.FindAllStringSubmatchIndex(raw, -1)
		if len(matches) == 0 {
			continue
		}
		// 文本位于最后一个时间戳之后；一行多个时间戳时各生成一行。
		text := strings.TrimSpace(raw[matches[len(matches)-1][1]:])
		if text == "" {
			continue
		}
		for _, mt := range matches {
			min, _ := strconv.Atoi(raw[mt[2]:mt[3]])
			sec, _ := strconv.ParseFloat(raw[mt[4]:mt[5]], 64)
			lines = append(lines, LyricLine{Time: float64(min)*60 + sec, Text: text})
		}
	}
	slices.SortFunc(lines, func(a, b LyricLine) int { return cmp.Compare(a.Time, b.Time) })
	return lines
}

// mergeTranslation 将翻译歌词按相同时间戳合并进原文行（原文在前）。
func mergeTranslation(lines, translation []LyricLine) {
	byTime := make(map[float64]int, len(lines))
	for i, l := range lines {
		if _, ok := byTime[l.Time]; !ok {
			byTime[l.Time] = i
		}
	}
	for _, t := range translation {
		if i, ok := byTime[t.Time]; ok {
			lines[i].Text += " " + t.Text
		}
	}
}
