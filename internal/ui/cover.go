// 封面的下载、解码、缓存与色块字符画缓存，以及在播曲目在左栏的呈现（nowPlaying）。

package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

const maxCoverBytes = 8 << 20

func coverRequestURL(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	switch {
	case err != nil:
		return nil, errors.New("无效封面地址")
	case u.Scheme == "file" && u.Path != "":
		return u, nil // 本地歌曲：后端从文件导出到缓存目录的封面
	case (u.Scheme == "https" || u.Scheme == "http") && u.Host != "":
	default:
		return nil, errors.New("无效封面地址")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "music.126.net" || strings.HasSuffix(host, ".music.126.net") {
		u.Scheme = "https"
		query := u.Query()
		query.Set("param", "1024y1024")
		u.RawQuery = query.Encode()
	}
	return u, nil
}

// coverClient 封面专用客户端：不复用连接、整个请求限时。默认客户端会把网络变化前留下的
// 空闲连接拿来复用，请求排在失效连接上直到超时，表现就是封面转圈很久才报错。
var coverClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 5 * time.Second,
	},
}

// fetchCoverBytes 取回封面图片字节：file 地址读本地文件，其余走 HTTP。
func fetchCoverBytes(ctx context.Context, u *url.URL) ([]byte, error) {
	if u.Scheme == "file" {
		data, err := os.ReadFile(u.Path)
		if err != nil {
			return nil, fmt.Errorf("读取封面失败: %w", err)
		}
		if len(data) > maxCoverBytes {
			return nil, errors.New("封面超过 8 MiB 下载上限")
		}
		return data, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", "https://music.163.com/")
	resp, err := coverClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("封面服务器无响应（网络不稳或图片 CDN 不可达）")
		}
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return nil, fmt.Errorf("下载封面失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("封面服务器返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxCoverBytes {
		return nil, fmt.Errorf("封面超过 8 MiB 下载上限（%d 字节）", resp.ContentLength)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取封面失败: %w", err)
	}
	if len(data) > maxCoverBytes {
		return nil, errors.New("封面超过 8 MiB 下载上限")
	}
	return data, nil
}

type coverCache struct {
	mu     sync.Mutex
	images map[string]image.Image
	order  []string
}

func (c *coverCache) load(ctx context.Context, address string) (image.Image, error) {
	c.mu.Lock()
	img := c.images[address]
	c.mu.Unlock()
	if img != nil {
		return img, nil
	}
	u, err := coverRequestURL(address)
	if err != nil {
		return nil, err
	}
	data, err := fetchCoverBytes(ctx, u)
	if err != nil {
		return nil, err
	}
	img, err = decodeCover(data)
	if err != nil {
		return nil, fmt.Errorf("解码封面失败: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.images == nil {
		c.images = make(map[string]image.Image)
	}
	if c.images[address] == nil {
		if len(c.order) >= 8 {
			delete(c.images, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, address)
	}
	c.images[address] = img
	return img, nil
}

func decodeCover(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, errors.New("封面尺寸不可用")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	x, y := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	return resizeCover(img, image.Rect(x, y, x+side, y+side), min(1024, side), min(1024, side)), nil
}

// resizeCover 按像素区域平均颜色；只在加载封面或改变显示尺寸时调用。
func resizeCover(src image.Image, bounds image.Rectangle, width, height int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		y0 := bounds.Min.Y + y*bounds.Dy()/height
		y1 := min(bounds.Max.Y, max(y0+1, bounds.Min.Y+(y+1)*bounds.Dy()/height))
		for x := range width {
			x0 := bounds.Min.X + x*bounds.Dx()/width
			x1 := min(bounds.Max.X, max(x0+1, bounds.Min.X+(x+1)*bounds.Dx()/width))
			var red, green, blue, alpha uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					r, g, b, a := src.At(sx, sy).RGBA()
					red += uint64(r)
					green += uint64(g)
					blue += uint64(b)
					alpha += uint64(a)
				}
			}
			n := uint64((x1 - x0) * (y1 - y0))
			dst.SetRGBA(x, y, color.RGBA{uint8((red / n) >> 8), uint8((green / n) >> 8), uint8((blue / n) >> 8), uint8((alpha / n) >> 8)})
		}
	}
	return dst
}

type coverModel struct {
	url             string
	image           image.Image
	art             string
	width, height   int
	background      string
	loading, failed bool
	errorText       string
	seq             int
	cancel          context.CancelFunc
	cache           *coverCache
}

type coverLoadedMsg struct {
	url   string
	seq   int
	image image.Image
	err   error
}

func (m *Model) syncCover() tea.Cmd {
	address := ""
	if m.st.Playing != nil {
		address = m.st.Playing.Song.CoverURL
	}
	if address != m.cover.url {
		if m.cover.cancel != nil {
			m.cover.cancel()
		}
		m.cover.seq++
		m.cover.url, m.cover.image, m.cover.art = address, nil, ""
		m.cover.loading, m.cover.failed = false, false
		m.cover.errorText = ""
	}
	if !m.current().embedsCover() {
		return nil
	}
	m.refreshCoverArt()
	if address == "" || m.cover.image != nil || m.cover.loading || m.cover.failed {
		return nil
	}
	if m.cover.cache == nil {
		m.cover.cache = &coverCache{}
	}
	cache, seq := m.cover.cache, m.cover.seq
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	m.cover.cancel, m.cover.loading = cancel, true
	return func() tea.Msg {
		defer cancel()
		img, err := cache.load(ctx, address)
		return coverLoadedMsg{url: address, seq: seq, image: img, err: err}
	}
}

func (m *Model) refreshCoverArt() {
	layout := songsLayout(m.width, m.bodyHeight(true), m.lyricLines)
	if layout.coverWidth == 0 || m.cover.image == nil {
		m.cover.art = ""
		return
	}
	if m.cover.art != "" && m.cover.width == layout.coverWidth && m.cover.height == layout.coverHeight && m.cover.background == m.theme.Colors.Background {
		return
	}
	m.cover.width, m.cover.height = layout.coverWidth, layout.coverHeight
	m.cover.background = m.theme.Colors.Background
	m.cover.art = renderCoverImage(m.cover.image, layout.coverWidth, layout.coverHeight, m.theme.BackgroundColor())
}

// nowPlaying 汇总在播曲目在左栏的呈现：曲目信息，以及封面此刻的状态——色块字符画、
// 终端图片占位符（图片已确认）、或不可用时的说明文字；没有在播曲目时为 nil。
// 供内嵌封面的页面（二级菜单）产出快照时调用。
func (m *Model) nowPlaying() *nowPlayingView {
	p := m.st.Playing
	if p == nil {
		return nil
	}
	np := &nowPlayingView{title: p.Song.Name, artist: p.Song.Artists, album: p.Song.Album, coverStatus: "暂无专辑封面"}
	if m.cover.loading {
		np.coverStatus = "正在加载封面…"
	} else if m.cover.failed {
		np.coverStatus = "封面加载失败\n" + m.cover.errorText + "\n按 r 重试"
	}
	np.art = m.cover.art
	if m.graphics.ready {
		np.art = renderGraphicsPlaceholder(m.graphics.id, m.graphics.width, m.graphics.height)
	} else if m.graphics.allowed && !m.graphics.failed && m.graphics.profile == colorprofile.TrueColor {
		// 原生图片路径可用：先不显示色块，等图片确认，避免闪一下色块再换图。
		np.art = ""
		if m.cover.image != nil {
			np.coverStatus = "正在显示封面…"
		}
	}
	return np
}
