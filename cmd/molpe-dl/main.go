// molpe-dl 把网易云歌单保存为带完整标签（歌名、艺术家、专辑、封面、歌词）的本地
// FLAC 文件，供本地播放器直接使用。复用 molpe 的登录态（默认读取正式版的
// session.json），与播放器本身互不影响。
//
//	molpe-dl -list                列出歌单的 ID 与名称
//	molpe-dl -p 歌单              下载整个歌单到 <out>/<歌单名>/
//	molpe-dl -p 歌单 歌曲ID...     只下载歌单内的指定歌曲（同一目录）
//
// 歌单可以写 ID、分享链接或名称（须与歌单名完全一致）。目录里已有的歌曲按文件内嵌
// 的歌曲 ID 识别，重复运行不会重复下载。默认请求 Hi-Res，曲目没有更高音质时由服务
// 端回退；拿不到无损的曲目跳过。为保护账号，默认单线程并在相邻歌曲之间随机停顿，
// 遇到服务端拒绝请求（风控）或连续失败即整批停止。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"molpe/internal/config"
	"molpe/internal/downloader"
	"molpe/internal/netease"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "molpe-dl：把网易云歌单下载为带标签与歌词的 FLAC 文件")
		fmt.Fprintln(os.Stderr, "\n用法：")
		fmt.Fprintln(os.Stderr, "  molpe-dl -list                    列出歌单")
		fmt.Fprintln(os.Stderr, "  molpe-dl -p 歌单 [歌曲ID...]       下载整个歌单或其中的指定歌曲")
		fmt.Fprintln(os.Stderr, "\n歌单可写 ID、分享链接或名称（须与歌单名完全一致）。选项：")
		flag.PrintDefaults()
	}
	var (
		list     = flag.Bool("list", false, "列出歌单的 ID 与名称")
		playlist = flag.String("p", "", "歌单 ID、分享链接或名称")
		out      = flag.String("out", defaultOutDir(), "保存目录，每个歌单一个子目录")
		level    = flag.String("level", downloader.DefaultLevel, "请求的音质：hires / lossless / exhigh / higher / standard")
		workers  = flag.Int("workers", 1, "并发下载数")
		pause    = flag.Duration("pause", downloader.DefaultPause, "相邻两首歌之间的最小停顿（实际随机取 1~2 倍），负数不停顿")
		cover    = flag.Int("cover", downloader.DefaultCoverSize, "封面最长边像素，-1 为原图")
		lyrics   = flag.String("lyrics", "both", "歌词：both（原文+译文）/ orig（仅原文）/ none")
		session  = flag.String("session", "", "登录会话文件（默认 molpe 正式版的 session.json）")
		dryRun   = flag.Bool("dry-run", false, "只列出各曲会下载还是跳过，不下载")
	)
	flag.Parse()
	if err := run(*list, *playlist, *out, *level, *workers, *pause, *cover, *lyrics, *session, *dryRun, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

// run 是主流程：确认登录态、解析歌单、列出或下载。
func run(list bool, playlistSpec, out, level string, workers int, pause time.Duration, cover int,
	lyrics, session string, dryRun bool, args []string) error {
	lyricsMode, err := parseLyricsMode(lyrics)
	if err != nil {
		return err
	}
	if !list && playlistSpec == "" {
		flag.Usage()
		os.Exit(2)
	}
	if session == "" {
		session = filepath.Join(config.DefaultDirs().Data, "session.json")
	}
	client, err := netease.NewClient(session)
	if err != nil {
		return fmt.Errorf("加载登录态失败: %w", err)
	}
	acct, err := client.AccountInfo()
	if err != nil {
		return fmt.Errorf("查询登录态失败: %w", err)
	}
	if acct == nil {
		return errors.New("未登录：请先运行 molpe 扫码登录")
	}
	playlists, err := client.UserPlaylists(acct.ID)
	if err != nil {
		return err
	}
	if list {
		for _, p := range playlists {
			kind := "收藏"
			if p.Created {
				kind = "创建"
			}
			fmt.Printf("%-12d %s（%d 首，%s）\n", p.ID, p.Name, p.TrackCount, kind)
		}
		return nil
	}

	p, err := resolvePlaylist(playlistSpec, playlists)
	if err != nil {
		return err
	}
	songs, err := client.PlaylistSongs(p.ID)
	if err != nil {
		return err
	}
	if ids := parseIDs(args); len(ids) > 0 {
		songs, err = selectSongs(client, songs, ids)
		if err != nil {
			return err
		}
	}
	dir := filepath.Join(out, downloader.SanitizeName(p.Name))
	fmt.Printf("歌单「%s」%d 首 → %s\n", p.Name, len(songs), dir)
	if dryRun {
		existing := downloader.ExistingSongs(dir)
		for _, s := range songs {
			state := "下载"
			if _, ok := existing[s.ID]; ok {
				state = "跳过（已有）"
			}
			fmt.Printf("  %-8s %-12d %s\n", state, s.ID, title(s))
		}
		return nil
	}

	opts := downloader.Options{Level: level, Workers: workers, Pause: pause, CoverSize: cover, Lyrics: lyricsMode}
	dl := downloader.New(client, opts)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	start := time.Now()
	reported := 0
	results := dl.DownloadAll(ctx, songs, dir, func(r downloader.Result, done, total int) {
		reported++
		fmt.Printf("[%d/%d] %s\n", done, total, describe(r))
	})
	printSummary(results, time.Since(start), reported)
	return nil
}

// resolvePlaylist 按 ID、分享链接或名称在歌单列表里找到对应歌单。
func resolvePlaylist(spec string, playlists []netease.Playlist) (netease.Playlist, error) {
	if id, ok := playlistID(spec); ok {
		for _, p := range playlists {
			if p.ID == id {
				return p, nil
			}
		}
		return netease.Playlist{}, fmt.Errorf("账号下没有 ID 为 %d 的歌单", id)
	}
	var matches []netease.Playlist
	for _, p := range playlists {
		if p.Name == spec {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 0:
		return netease.Playlist{}, fmt.Errorf("没有名为「%s」的歌单，用 -list 查看歌单列表", spec)
	case 1:
		return matches[0], nil
	}
	var ids []string
	for _, m := range matches {
		ids = append(ids, strconv.FormatInt(m.ID, 10))
	}
	return netease.Playlist{}, fmt.Errorf("有 %d 个歌单都叫「%s」，请改用 ID：%s", len(matches), spec, strings.Join(ids, "、"))
}

// playlistID 从纯数字或分享链接（...?id=123...）里解析歌单 ID。
func playlistID(spec string) (int64, bool) {
	s := strings.TrimSpace(spec)
	if i := strings.Index(s, "id="); i >= 0 {
		s = s[i+3:]
		if j := strings.IndexAny(s, "&#/"); j >= 0 {
			s = s[:j]
		}
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0
}

// parseIDs 解析命令行里的歌曲 ID 参数。
func parseIDs(args []string) []int64 {
	var ids []int64
	for _, a := range args {
		if id, err := strconv.ParseInt(a, 10, 64); err == nil && id > 0 {
			ids = append(ids, id)
		} else {
			fmt.Fprintf(os.Stderr, "忽略不是歌曲 ID 的参数: %q\n", a)
		}
	}
	return ids
}

// selectSongs 把歌单曲目缩到指定的歌曲；不在歌单里的 ID 另行查详情。
func selectSongs(client *netease.Client, songs []netease.Song, ids []int64) ([]netease.Song, error) {
	wanted := make(map[int64]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	var kept, missing []netease.Song
	for _, s := range songs {
		if wanted[s.ID] {
			kept = append(kept, s)
			delete(wanted, s.ID)
		}
	}
	for id := range wanted {
		missing = append(missing, netease.Song{ID: id})
	}
	if len(missing) > 0 {
		var idArgs []int64
		for _, m := range missing {
			idArgs = append(idArgs, m.ID)
		}
		extra, err := client.SongDetails(idArgs)
		if err != nil {
			return nil, fmt.Errorf("歌单外歌曲查询详情失败: %w", err)
		}
		kept = append(kept, extra...)
	}
	return kept, nil
}

func parseLyricsMode(s string) (downloader.LyricsMode, error) {
	switch s {
	case "both":
		return downloader.LyricsBilingual, nil
	case "orig":
		return downloader.LyricsOriginal, nil
	case "none":
		return downloader.LyricsNone, nil
	}
	return 0, fmt.Errorf("未知的歌词模式 %q（可选 both / orig / none）", s)
}

// defaultOutDir 是默认保存目录：XDG 音乐目录下的 molpe 子目录。
func defaultOutDir() string {
	music := filepath.Join(home(), "Music")
	if data, err := os.ReadFile(filepath.Join(home(), ".config", "user-dirs.dirs")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(line, "XDG_MUSIC_DIR="); ok {
				v = strings.Trim(strings.TrimSpace(v), `"`)
				music = strings.ReplaceAll(v, "$HOME", home())
			}
		}
	}
	return filepath.Join(music, "molpe")
}

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

// title 是「歌名 - 艺术家」形式的一行标识。
func title(s netease.Song) string {
	name := s.Name
	if s.Artists != "" {
		name += " - " + strings.ReplaceAll(s.Artists, "/", ", ")
	}
	return name
}

// describe 把一条下载结果渲染成一行。
func describe(r downloader.Result) string {
	mark, note := "+ 已下载", ""
	switch {
	case errors.Is(r.Err, downloader.ErrAborted):
		return "! 未处理  " + title(r.Song) + "  （" + r.Err.Error() + "）"
	case r.Skipped:
		return "= 已有    " + title(r.Song)
	case r.Err != nil:
		return "x 失败    " + title(r.Song) + "  " + r.Err.Error()
	case r.Note != "":
		note = "  （" + r.Note + "）"
	}
	return fmt.Sprintf("%s  %s  %s %s%s", mark, title(r.Song), r.Level, humanSize(r.Size), note)
}

// printSummary 汇总整批结果，并把失败项再列一遍方便回看。
func printSummary(results []downloader.Result, elapsed time.Duration, reported int) {
	var ok, skipped, failed, aborted int
	var bytes int64
	var failures []string
	for _, r := range results {
		switch {
		case errors.Is(r.Err, downloader.ErrAborted):
			aborted++
		case r.Skipped:
			skipped++
		case r.Err != nil:
			failed++
			failures = append(failures, title(r.Song)+"  "+r.Err.Error())
		default:
			ok++
			bytes += r.Size
		}
	}
	fmt.Printf("\n完成：下载 %d 首（%s，用时 %s），已有跳过 %d，失败 %d", ok, humanSize(bytes), elapsed.Round(time.Second), skipped, failed)
	if aborted > 0 {
		fmt.Printf("，未处理 %d", aborted)
		if reported < len(results) {
			fmt.Printf("\n中止原因: %v", results[reported].Err)
		}
	}
	fmt.Println()
	for _, f := range failures {
		fmt.Println("  失败:", f)
	}
	if ok+skipped+failed+aborted > 0 && failed+aborted > 0 {
		os.Exit(1)
	}
}

// humanSize 把字节数格式化为 MB / GB。
func humanSize(n int64) string {
	if f := float64(n); f >= 1<<30 {
		return fmt.Sprintf("%.2f GB", f/(1<<30))
	} else {
		return fmt.Sprintf("%.1f MB", f/(1<<20))
	}
}
