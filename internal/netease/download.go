package netease

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// DownloadURL 是客户端下载接口给出的文件地址及其实际音质信息。
type DownloadURL struct {
	URL       string
	Level     string // 实际获得的音质；请求的音质不可用时由服务端回退到较低等级
	Size      int64
	Type      string // flac / mp3 等
	MD5       string // 文件摘要，用于校验下载完整性
	FreeTrial bool   // true 表示只是试听片段（账号对该曲没有完整播放权限）
}

// ErrFreeTrial 表示该曲只提供试听片段。
var ErrFreeTrial = errors.New("该曲仅提供试听片段")

// ErrNoURL 表示下载接口没有给出地址（接口正常响应，但曲目不开放下载）；
// 这类曲目往往仍可通过播放地址接口获得文件。
var ErrNoURL = errors.New("没有可用的下载地址（版权或权限限制）")

// DownloadURL 按指定音质获取歌曲的下载地址（官方客户端的下载接口）。
//
// 与播放地址接口 SongURL 相比多给出文件 md5 与试听片段标记：前者用于校验
// 下载完整性，后者避免把试听片段当成整首歌保存。与 SongURL 一样要求登录，
// 并以完整的 PC 客户端档案请求。
func (c *Client) DownloadURL(id int64, quality string) (*DownloadURL, error) {
	if !c.LoggedIn() {
		return nil, ErrNotLoggedIn
	}
	op := fmt.Sprintf("获取歌曲 %d 下载地址", id)
	code, body, err := c.call(op, "/api/song/enhance/download/url/v1", map[string]any{
		"id":          strconv.FormatInt(id, 10),
		"level":       NormalizeQuality(quality),
		"immerseType": "c51",
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, requestError(op, code, body)
	}
	var resp struct {
		Code int `json:"code"`
		Data *struct {
			URL       string           `json:"url"`
			Level     string           `json:"level"`
			Size      int64            `json:"size"`
			Type      string           `json:"type"`
			MD5       string           `json:"md5"`
			FreeTrial *json.RawMessage `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析歌曲 %d 下载地址失败: %w", id, err)
	}
	if resp.Code != 200 || resp.Data == nil || resp.Data.URL == "" {
		if resp.Data != nil && resp.Data.FreeTrial != nil {
			return nil, fmt.Errorf("歌曲 %d: %w", id, ErrFreeTrial)
		}
		return nil, fmt.Errorf("歌曲 %d: %w", id, ErrNoURL)
	}
	d := resp.Data
	return &DownloadURL{
		URL:       d.URL,
		Level:     d.Level,
		Size:      d.Size,
		Type:      d.Type,
		MD5:       d.MD5,
		FreeTrial: d.FreeTrial != nil,
	}, nil
}
