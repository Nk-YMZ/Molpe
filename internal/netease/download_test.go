package netease

import (
	"errors"
	"strings"
	"testing"
)

func TestDownloadURL(t *testing.T) {
	c, rec := newClient(t, false, replyJSON(`{"code":200}`))
	if _, err := c.DownloadURL(1, "hires"); !errors.Is(err, ErrNotLoggedIn) || len(rec.hits) != 0 {
		t.Fatalf("未登录应直接报错且不发请求: err=%v 请求数=%d", err, len(rec.hits))
	}

	c, rec = newClient(t, true, replyJSON(`{"code":200,"data":{"id":1,"url":"https://m701.music.126.net/x.flac",
		"br":1536000,"size":40491562,"md5":"abc123","type":"flac","level":"hires","encodeType":"flac","code":200}}`))
	u, err := c.DownloadURL(1, "hires")
	if err != nil {
		t.Fatal(err)
	}
	if u.URL != "https://m701.music.126.net/x.flac" || u.Level != "hires" || u.Size != 40491562 ||
		u.Type != "flac" || u.MD5 != "abc123" || u.FreeTrial {
		t.Fatalf("下载地址不对: %+v", u)
	}
	hit := rec.hits[0]
	if hit.path != "/api/song/enhance/download/url/v1" || hit.data["id"] != "1" || hit.data["level"] != "hires" {
		t.Fatalf("下载地址请求不对: %+v", hit)
	}

	// 无权限的曲只有试听片段：地址照给，但必须带试听标记。
	c, _ = newClient(t, true, replyJSON(`{"code":200,"data":{"url":"https://x/clip.flac","type":"flac",
		"level":"standard","freeTrialInfo":{"start":0,"end":60,"type":1}}}`))
	u, err = c.DownloadURL(2, "hires")
	if err != nil || !u.FreeTrial {
		t.Fatalf("试听片段应带标记: %+v err=%v", u, err)
	}

	// 无地址（版权下架）是明确的业务结果。
	c, _ = newClient(t, true, replyJSON(`{"code":200,"data":{"url":null,"code":404}}`))
	if _, err := c.DownloadURL(3, "hires"); err == nil || !strings.Contains(err.Error(), "没有可用下载地址") {
		t.Fatalf("无地址应明确报错: %v", err)
	}
}
