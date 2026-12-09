// Package downloader 把网易云歌曲保存为带完整标签（歌名、艺术家、专辑、封面、
// 歌词）的本地 FLAC 文件，供本地播放器直接解析。
//
// 复用 netease 包的登录态与接口：下载地址走官方客户端的下载接口，默认请求 Hi-Res，
// 曲目没有更高音质时由服务端回退；拿不到无损（接口给的是 mp3）或只有试听片段的
// 曲目报错跳过，不降级保存。音频流边下载边处理：读出原始元数据块后换上新的标签与
// 封面，音频帧原样落盘，期间对原始字节计算 md5 与大小用于校验；全部写到临时文件，
// 校验通过才改名为目标文件，失败不留半成品。目录里已有的歌曲按文件内嵌的歌曲 ID
// 识别，重复下载直接跳过。
//
// 下载按 ctx 取消；没有周期性活动，并发由固定数量的 worker 承担。
package downloader

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"molpe/internal/netease"
)

// 默认值。
const (
	DefaultLevel     = "hires"
	DefaultCoverSize = 1024
	// DefaultPause 是相邻两首歌之间的最小停顿（实际在 Pause 到 2×Pause 之间随机），
	// 避免请求过密触发服务端风控。
	DefaultPause = 3 * time.Second
	// maxConsecutiveErrors 是连续失败多少首后放弃整批（多为网络或风控问题，继续硬闯无益）。
	maxConsecutiveErrors = 3
	// maxCoverBytes 是封面下载上限，防止异常响应撑爆内存。
	maxCoverBytes = 16 << 20
)

// ErrAborted 表示该曲没有处理：此前的错误（服务端拒绝请求、连续失败或取消）让整批下载停止了。
var ErrAborted = errors.New("下载已中止")

// LyricsMode 决定歌词如何写入。
type LyricsMode int

const (
	// LyricsBilingual 原文与译文都写入，译文行紧跟同时间戳的原文行。
	LyricsBilingual LyricsMode = iota
	// LyricsOriginal 仅写入原文。
	LyricsOriginal
	// LyricsNone 不写歌词。
	LyricsNone
)

// Options 是下载选项；零值可用。
type Options struct {
	Level     string        // 请求的音质，空为 hires；实际得到的以 Result.Level 为准
	Workers   int           // 并发下载数，<=0 为 1
	Pause     time.Duration // 相邻两首歌之间的最小停顿，0 为 DefaultPause，负数不停顿
	CoverSize int           // 封面最长边像素，0 为 1024，负数为原图
	Lyrics    LyricsMode    // 歌词写入方式
}

// Result 是一首歌的下载结果。
type Result struct {
	Song    netease.Song
	Path    string // 最终文件路径；已存在而跳过时为那个已有文件
	Level   string // 实际音质（hires / lossless），跳过或失败时为空
	Size    int64  // 文件大小（字节）
	Skipped bool   // 目录里已有该曲，没有下载
	Note    string // 非致命的提示（如无歌词、封面获取失败）
	Err     error  // 失败原因
}

// Downloader 下载歌曲到本地目录，可并发使用。
type Downloader struct {
	client *netease.Client
	http   *http.Client
	opts   Options
}

// New 创建下载器；client 须已登录（登录态不足的曲目在结果里报错）。
func New(client *netease.Client, opts Options) *Downloader {
	if opts.Level == "" {
		opts.Level = DefaultLevel
	}
	if opts.Workers <= 0 {
		opts.Workers = 1
	}
	if opts.CoverSize == 0 {
		opts.CoverSize = DefaultCoverSize
	}
	if opts.Pause == 0 {
		opts.Pause = DefaultPause
	}
	// 大文件下载不设整体超时，只限制响应头的等待；取消由 ctx 控制。
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 15 * time.Second
	return &Downloader{client: client, http: &http.Client{Transport: transport}, opts: opts}
}

// Download 下载一首歌到 dir（已存在则跳过）。
func (d *Downloader) Download(ctx context.Context, song netease.Song, dir string) Result {
	var mu sync.Mutex
	return d.download(ctx, song, dir, ExistingSongs(dir), &mu)
}

// DownloadAll 把歌曲下载到 dir，返回与 songs 一一对应的结果；每完成一首调用
// 一次 report（可为 nil），done 是已完成数（含跳过与失败）。
//
// 出于对账号安全的谨慎，遇到服务端拒绝请求（netease.IsStatusError，如风控 -460）、
// 连续失败 maxConsecutiveErrors 首或 ctx 取消时整批停止：之后的歌曲不再处理，
// 结果带 ErrAborted 与原因。相邻两首歌之间按 Pause 随机停顿。
func (d *Downloader) DownloadAll(ctx context.Context, songs []netease.Song, dir string, report func(r Result, done, total int)) []Result {
	results := make([]Result, len(songs))
	if len(songs) == 0 {
		return results
	}
	index := ExistingSongs(dir)
	var mu sync.Mutex // 保护 index、results、done、abort 与 report
	done, failures := 0, 0
	var abort error
	stop := func(cause error) {
		if abort == nil {
			abort = cause
		}
	}
	var wg sync.WaitGroup
	for w := 0; w < min(d.opts.Workers, len(songs)); w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := w; i < len(songs); i += d.opts.Workers {
				mu.Lock()
				cause := abort
				mu.Unlock()
				if cause == nil && ctx.Err() != nil {
					cause = ctx.Err()
					mu.Lock()
					stop(cause)
					mu.Unlock()
				}
				if cause != nil {
					results[i] = Result{Song: songs[i], Err: fmt.Errorf("%w: %v", ErrAborted, cause)}
					continue
				}
				if i >= d.opts.Workers {
					d.pause(ctx)
				}
				r := d.download(ctx, songs[i], dir, index, &mu)
				mu.Lock()
				results[i] = r
				done++
				switch {
				case r.Err != nil && netease.IsStatusError(r.Err):
					// 服务端明确拒绝（风控、频率限制等）：立即停止，不再发请求。
					stop(fmt.Errorf("服务端拒绝了请求，为避免触发风控已停止: %v", r.Err))
				case r.Err != nil && !errors.Is(r.Err, context.Canceled):
					if failures++; failures >= maxConsecutiveErrors {
						stop(fmt.Errorf("连续 %d 首失败，已停止", failures))
					}
				default:
					failures = 0
				}
				if report != nil {
					report(results[i], done, len(songs))
				}
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	return results
}

// pause 在两首歌之间停顿 Pause 到 2×Pause 之间的随机时长；ctx 取消时提前结束。
func (d *Downloader) pause(ctx context.Context) {
	if d.opts.Pause < 0 {
		return
	}
	wait := d.opts.Pause + time.Duration(rand.Int64N(int64(d.opts.Pause)+1))
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// download 下载一首歌：目录内已有则跳过；否则取地址、拉封面与歌词、边下载边写标签。
func (d *Downloader) download(ctx context.Context, song netease.Song, dir string, index map[int64]string, mu *sync.Mutex) Result {
	mu.Lock()
	name, exists := index[song.ID]
	mu.Unlock()
	if exists {
		return Result{Song: song, Path: filepath.Join(dir, name), Skipped: true}
	}
	u, err := d.resolveURL(song.ID)
	if err != nil {
		return Result{Song: song, Err: err}
	}
	// 封面与歌词和音频并行获取；音频连接建立后它们通常已经就位。
	coverCh := make(chan coverResult, 1)
	go func() { coverCh <- d.fetchCover(ctx, song.CoverURL) }()
	lyricCh := make(chan lyricResult, 1)
	go func() { lyricCh <- d.fetchLyrics(song.ID) }()
	out, err := d.save(ctx, song, u, dir, coverCh, lyricCh)
	res := Result{Song: song, Path: out.path, Level: u.Level, Size: out.size, Note: out.note, Err: err}
	if err != nil {
		return res
	}
	mu.Lock()
	index[song.ID] = filepath.Base(out.path)
	mu.Unlock()
	return res
}

// resolveURL 取下载地址并确认是无损文件：先按配置的音质请求（服务端会按曲目与
// 账号权限自动回退），得到的不是 FLAC 时再按 lossless 试一次；只有试听片段或
// 两种音质都不是 FLAC 时报错。下载接口不开放下载的曲目（ErrNoURL）改走播放地址
// 接口——那是同一个 CDN 文件，只是没有 md5 可校验。
func (d *Downloader) resolveURL(songID int64) (*netease.DownloadURL, error) {
	lookup := func(level string) (*netease.DownloadURL, error) {
		u, err := d.client.DownloadURL(songID, level)
		if errors.Is(err, netease.ErrNoURL) {
			var s *netease.SongURL
			if s, err = d.client.SongURL(songID, level); err == nil {
				u = &netease.DownloadURL{URL: s.URL, Level: s.Level, Size: s.Size, Type: s.Type, FreeTrial: s.FreeTrial}
			}
		}
		return u, err
	}
	u, err := lookup(d.opts.Level)
	if err != nil {
		return nil, err
	}
	if u.FreeTrial {
		return nil, errors.New("仅有试听片段（账号没有完整播放权限）")
	}
	if u.Type == "flac" {
		return u, nil
	}
	if d.opts.Level != "lossless" {
		if u2, err := lookup("lossless"); err == nil && u2.Type == "flac" && !u2.FreeTrial {
			return u2, nil
		}
	}
	return nil, fmt.Errorf("没有无损音质（接口给的是 %s %s）", u.Level, u.Type)
}

// coverResult / lyricResult 是封面与歌词的获取结果。
type coverResult struct {
	data []byte
	mime string
	err  error
}

type lyricResult struct {
	orig, trans []netease.LyricLine
	err         error
}

// fetchCover 下载专辑封面；按 CoverSize 让网易云缩放（仅限其图片域名）。
func (d *Downloader) fetchCover(ctx context.Context, address string) coverResult {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return coverResult{err: errors.New("无效封面地址")}
	}
	if d.opts.CoverSize > 0 {
		host := strings.ToLower(u.Hostname())
		if host == "music.126.net" || strings.HasSuffix(host, ".music.126.net") {
			q := u.Query()
			q.Set("param", fmt.Sprintf("%dy%d", d.opts.CoverSize, d.opts.CoverSize))
			u.RawQuery = q.Encode()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return coverResult{err: err}
	}
	req.Header.Set("Referer", "https://music.163.com/")
	resp, err := d.http.Do(req)
	if err != nil {
		return coverResult{err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return coverResult{err: fmt.Errorf("封面服务器返回 HTTP %d", resp.StatusCode)}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return coverResult{err: err}
	}
	if len(data) > maxCoverBytes {
		return coverResult{err: errors.New("封面超过大小上限")}
	}
	mime := http.DetectContentType(data)
	if mime != "image/jpeg" && mime != "image/png" {
		return coverResult{err: fmt.Errorf("封面不是图片（%s）", mime)}
	}
	return coverResult{data: data, mime: mime}
}

// fetchLyrics 拉取歌词的原文与译文行。
func (d *Downloader) fetchLyrics(songID int64) lyricResult {
	orig, trans, err := d.client.LyricLines(songID)
	return lyricResult{orig: orig, trans: trans, err: err}
}

// lyricText 按歌词模式生成要写入的 LRC 文本；没有歌词或模式为不写时为空。
func (d *Downloader) lyricText(song netease.Song, l lyricResult) string {
	if d.opts.Lyrics == LyricsNone || l.err != nil || len(l.orig) == 0 {
		return ""
	}
	return buildLRC(song, l.orig, l.trans, d.opts.Lyrics == LyricsBilingual)
}

// tagFields 汇总要写入文件的 Vorbis 评论字段：多位艺术家各写一条；歌曲 ID 用于
// 以后识别已下载的文件。
func tagFields(song netease.Song, lrc string) [][2]string {
	fields := [][2]string{{"TITLE", song.Name}}
	for _, a := range strings.Split(song.Artists, "/") {
		if a != "" {
			fields = append(fields, [2]string{"ARTIST", a})
		}
	}
	if song.Album != "" {
		fields = append(fields, [2]string{"ALBUM", song.Album})
	}
	if song.PublishTime > 0 {
		fields = append(fields, [2]string{"DATE", time.UnixMilli(song.PublishTime).Format("2006")})
	}
	if song.DiscNumber > 0 {
		fields = append(fields, [2]string{"DISCNUMBER", strconv.Itoa(song.DiscNumber)})
	}
	if song.TrackNumber > 0 {
		fields = append(fields, [2]string{"TRACKNUMBER", strconv.Itoa(song.TrackNumber)})
	}
	if lrc != "" {
		fields = append(fields, [2]string{"LYRICS", lrc})
	}
	return append(fields, [2]string{songIDTag, strconv.FormatInt(song.ID, 10)})
}

// saveOutcome 是一次成功写入的结果。
type saveOutcome struct {
	path string
	size int64
	note string
}

// countingReader 统计从底层读取的字节数。
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// save 执行一次下载：建立音频连接后等封面与歌词就位，再边读音频流边写临时文件，
// 校验大小与 md5 通过后改名为目标文件，并写同名歌词文件。失败时清理临时文件。
func (d *Downloader) save(ctx context.Context, song netease.Song, u *netease.DownloadURL, dir string, coverCh <-chan coverResult, lyricCh <-chan lyricResult) (out saveOutcome, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return out, fmt.Errorf("创建目录失败: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.URL, nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("User-Agent", "molpe-dl")
	resp, err := d.http.Do(req)
	if err != nil {
		return out, fmt.Errorf("连接音频服务器失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("音频服务器返回 HTTP %d", resp.StatusCode)
	}
	target := availablePath(dir, songFileName(song))
	tmp := target + ".part"
	_ = os.Remove(tmp) // 上次异常退出可能留下的残片
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return out, fmt.Errorf("创建临时文件失败: %w", err)
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()

	// 对原始文件的字节计算 md5 与大小，边读边校验，不多读一遍。
	hash := md5.New()
	count := &countingReader{r: io.TeeReader(resp.Body, hash)}
	br := bufio.NewReader(count)
	cover, lyric := <-coverCh, <-lyricCh
	lrc := d.lyricText(song, lyric)
	if err = writeTagged(f, br, tagFields(song, lrc), cover.data, cover.mime); err != nil {
		return out, fmt.Errorf("写入文件失败: %w", err)
	}
	if err = f.Close(); err != nil {
		return out, err
	}
	if u.Size > 0 && count.n != u.Size {
		err = fmt.Errorf("文件大小不符（接口 %d 字节，实际 %d 字节）", u.Size, count.n)
		return out, err
	}
	if resp.ContentLength >= 0 && count.n != resp.ContentLength {
		err = fmt.Errorf("下载不完整（应有 %d 字节，实际 %d 字节）", resp.ContentLength, count.n)
		return out, err
	}
	if u.MD5 != "" && !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), u.MD5) {
		err = errors.New("文件 md5 校验不符")
		return out, err
	}
	if err = os.Rename(tmp, target); err != nil {
		return out, fmt.Errorf("保存文件失败: %w", err)
	}
	out.path, out.size = target, count.n
	var notes []string
	if cover.err != nil {
		notes = append(notes, "封面获取失败: "+cover.err.Error())
	}
	switch {
	case lyric.err != nil && d.opts.Lyrics != LyricsNone:
		notes = append(notes, "歌词获取失败: "+lyric.err.Error())
	case lrc == "" && d.opts.Lyrics != LyricsNone:
		notes = append(notes, "无歌词")
	case lrc != "":
		lrcPath := strings.TrimSuffix(target, ".flac") + ".lrc"
		if werr := os.WriteFile(lrcPath, []byte(lrc), 0o644); werr != nil {
			notes = append(notes, "歌词文件写入失败: "+werr.Error())
		}
	}
	out.note = strings.Join(notes, "；")
	return out, nil
}
