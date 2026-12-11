// Package netease 封装对网易云音乐接口的访问。
//
// 全部接口走 EAPI（官方客户端通道），并以固定的 PC 客户端身份请求。加解密、
// 会话与传输层为自研实现（仅标准库）；传输使用 req/v3 模拟 Chrome TLS 指纹，
// 以通过服务端对握手特征的风控识别。
package netease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/imroc/req/v3"
	utls "github.com/refraction-networking/utls"
)

// PC 客户端档案。os/appver/osver/channel 与 User-Agent 必须是一套真实存在的
// 客户端组合，实测（2026-11）：头字段残缺（如空 appver）时 interface 域名认不出
// 登录态，且播放地址的 Hi-Res 被标成 lossless；os=pc 配手机端 UA 取播放地址
// 稳定返回 -460（网络环境存在风险）。
const (
	deviceOS      = "pc"
	deviceAppver  = "3.1.29.205117"
	deviceOsver   = "Microsoft-Windows-10-Professional-build-19045-64bit"
	deviceChannel = "netease"
	deviceUA      = "Mozilla/5.0 (Windows NT 10.0; WOW64) AppleWebKit/537.36 (KHTML, like Gecko) Safari/537.36 Chrome/91.0.4472.164 NeteaseMusicDesktop/3.1.29.205117"
)

// eapiHosts 是 EAPI 入口地址，按优先级排列（四个入口实测等价）。某个入口传输
// 失败或返回非 JSON（如网关 502 页面）时顺延到下一个，成功后保持使用该入口。
var eapiHosts = []string{
	"https://interfacepc.music.163.com",
	"https://interface3.music.163.com",
	"https://interface.music.163.com",
	"https://music.163.com",
}

// requestTimeout 是一次接口调用（含入口顺延）的总时限，弱网下不悬挂。
const requestTimeout = 15 * time.Second

// connectTimeout 是单个入口建立连接（域名解析、TCP 连接与 TLS 握手）的时限：连得上
// 的入口在这之内一定连得上，连不上就不值得等满整个请求预算，把剩余预算留给下一个入口。
const connectTimeout = 4 * time.Second

// idleConnTimeout 是连接池里连接的空闲保留时间。默认 90 秒的空闲连接在网络断开又恢复后
// 已经失效，复用它发请求时写入会被内核默默排队、读取则一直等到超时——断网与恢复后的
// 第一次请求都要白挂满 requestTimeout 才报失败。只复用刚用过的连接，其余一律新建。
const idleConnTimeout = 3 * time.Second

// Client 以 PC 客户端身份访问网易云接口，可在多个 goroutine 中并发使用。
type Client struct {
	path    string // 会话文件
	mu      sync.Mutex
	sess    session
	http    *req.Client
	hosts   []string // 接口入口地址（含协议）
	host    int      // 当前使用的入口下标
	offline atomic.Bool
}

// Offline 报告最近一次接口请求是否因传输失败而没有完成（断网，或网易云不可达）。
// 这是被动判定：全部接口请求都经过 call，任一成功即清除、全部入口都失败即置位，
// 不做任何探测；主动探测只发生在用户按 r 触发的登录态确认上。
func (c *Client) Offline() bool { return c.offline.Load() }

// NewClient 创建客户端：加载会话文件（不存在则新建），首次升级时从旧版
// cookies 文件迁移登录凭据。没有登录凭据时同样创建成功，只是处于未登录态。
func NewClient(sessionFile string) (*Client, error) {
	c := &Client{
		path:  sessionFile,
		http:  newHTTPClient(),
		hosts: eapiHosts,
	}
	c.sess = loadSession(sessionFile)
	if c.sess.DeviceID == "" {
		c.sess.DeviceID = newDeviceID()
	}
	migrated := !c.sess.logged() && c.importLegacy()
	if err := saveSession(sessionFile, c.sess); err != nil {
		return nil, err
	}
	if migrated {
		_ = os.Remove(filepath.Join(filepath.Dir(sessionFile), legacyCookieFile))
		log.Printf("网易云: 已从旧版 cookies 文件迁移登录凭据")
	}
	return c, nil
}

// newHTTPClient 创建传输层：Chrome TLS 指纹、HTTP/1.1、连接阶段的时限与连接池的
// 空闲保留时间见各自的常量说明。
//
// 只用 HTTP/1.1：Chrome 指纹默认协商出 HTTP/2，同一入口的所有请求复用同一条长连接。
// 网络断开后这条连接已经失效，但只要上面还挂着没超时的请求它就不算空闲，空闲回收与
// CloseIdleConnections 都动不了它，之后每个请求都排在上面等到超时，网络恢复后也一样。
// HTTP/1.1 下每个请求各用一条连接，失效的连接空闲几秒即被回收。
func newHTTPClient() *req.Client {
	// Chrome 指纹原样，只把 ALPN 改成只报 http/1.1：库自带的 Chrome 指纹在 ALPN 里报 h2，
	// 服务端会真的协商出 HTTP/2；库的 ForceHTTP1 只管传输层不改 ALPN，两者混用会把 h2
	// 应答按 HTTP/1.1 解析。ALPN 的取值不属于 JA3 指纹的范畴。
	http := req.C().SetTLSFingerprintSpec(chromeSpecHTTP1).
		EnableForceHTTP1().
		SetTLSHandshakeTimeout(connectTimeout).
		SetDial(func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{Timeout: connectTimeout}).DialContext(ctx, network, addr)
		})
	http.GetTransport().IdleConnTimeout = idleConnTimeout
	return http
}

// chromeSpecHTTP1 返回 Chrome 的 ClientHello 规格，ALPN 只报 http/1.1。每次握手都重新
// 生成：规格里的扩展对象（如密钥份额）会在握手中被修改，并发握手共用一份会互相破坏。
func chromeSpecHTTP1() utls.ClientHelloSpec {
	spec, err := utls.UTLSIdToSpec(utls.HelloChrome_Auto)
	if err != nil {
		panic("utls: Chrome 指纹不可用: " + err.Error())
	}
	for _, ext := range spec.Extensions {
		if alpn, ok := ext.(*utls.ALPNExtension); ok {
			alpn.AlpnProtocols = []string{"http/1.1"}
		}
	}
	return spec
}

// SetEndpoints 替换接口入口地址（含协议），供测试注入本地服务。
func (c *Client) SetEndpoints(urls []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hosts, c.host = slices.Clone(urls), 0
}

// LoggedIn 报告本地是否存有登录凭据。
func (c *Client) LoggedIn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess.logged()
}

// SessionInfo 返回当前登录凭据的时间概况，供日志诊断（不含凭据内容）。
func (c *Client) SessionInfo() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sess.describe()
}

// call 发送一次 EAPI 请求，返回业务状态码与响应体。
//
// 返回的 error 只表示请求没能完成（带「网络传输错误」字样）；服务端的业务
// 状态码通过 code 交给调用方判断。响应下发的 MUSIC_U/__csrf/NMTID 会并入会话。
//
// 入口按顺序顺延：入口自身出问题（网关 502、非 JSON 响应）时换下一个；但连续两个入口
// 都在建立连接阶段失败，就是本机不通而不是入口的问题，不再试剩下的入口。
// 任一请求成功即清除离线标记，全部失败即置位。
func (c *Client) call(op, apiPath string, data map[string]any) (float64, []byte, error) {
	form, cookie, err := c.prepare(apiPath, data)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", op, err)
	}
	if c.offline.Load() {
		// 上次判定离线：不复用任何空闲连接，这次要么用新连接成功，要么干脆地失败。
		c.http.GetClient().CloseIdleConnections()
	}
	c.mu.Lock()
	start, hosts := c.host, c.hosts
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	order := append(slices.Clone(hosts[start:]), hosts[:start]...)
	var lastErr error
	strikes := 0 // 连续在建立连接阶段失败的入口数
	for i, host := range order {
		resp, err := c.http.R().SetContext(ctx).
			SetHeader("User-Agent", deviceUA).
			SetHeader("Cookie", cookie).
			SetFormData(form).
			Post(host + "/eapi/" + strings.TrimPrefix(apiPath, "/api/"))
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if err == nil && !json.Valid(resp.Bytes()) {
			err = errors.New("响应不是 JSON")
		}
		if err == nil {
			c.offline.Store(false)
			c.mu.Lock()
			c.host = (start + i) % len(hosts)
			c.mu.Unlock()
			body := resp.Bytes()
			c.absorb(resp.Header.Values("Set-Cookie"))
			code := 200.0 // 响应没有 code 字段时按成功处理
			var head struct {
				Code *float64 `json:"code"`
			}
			_ = json.Unmarshal(body, &head)
			if head.Code != nil {
				code = *head.Code
			}
			return code, body, nil
		}
		lastErr = err
		if !unreachable(err) {
			strikes = 0
		} else if strikes++; strikes >= maxUnreachable {
			break
		}
		if i < len(order)-1 {
			log.Printf("网易云: %s 在 %s 失败: %v，切换入口", op, host, err)
		}
	}
	c.offline.Store(true)
	return 0, nil, fmt.Errorf("%s（网络传输错误）: %w", op, lastErr)
}

// maxUnreachable 是连续多少个入口在建立连接阶段失败后判定为本机不通。
const maxUnreachable = 2

// unreachable 报告错误是否是「连不上」：域名解析、TCP 连接、TLS 握手没有完成或等待超时，
// 以及连接建立后对方一个字节都没回就关掉（EOF）。这些都是本机或链路不通的信号（经本地
// 代理/VPN 出网时，断网的表现正是秒级 EOF 而不是拨号错误）。入口服务器自身的问题
// （网关错误页、非 JSON 响应）不在此列，那才值得顺延到下一个入口。
func unreachable(err error) bool {
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var netErr net.Error
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true
	case errors.As(err, &dnsErr):
		return true
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return true
	case errors.As(err, &netErr) && netErr.Timeout():
		return true
	}
	return false
}

// prepare 生成一次请求的密文与 Cookie 头：头字段按官方 PC 客户端固定，
// 凭据与会话标识（MUSIC_U、NMTID、__csrf）取自当前会话。
func (c *Client) prepare(apiPath string, data map[string]any) (form map[string]string, cookie string, err error) {
	if data == nil {
		data = map[string]any{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	header := map[string]string{
		"osver":       deviceOsver,
		"deviceId":    c.sess.DeviceID,
		"os":          deviceOS,
		"appver":      deviceAppver,
		"versioncode": "140",
		"mobilename":  "",
		"buildver":    strconv.FormatInt(now.Unix(), 10),
		"resolution":  "1920x1080",
		"__csrf":      c.sess.CSRF,
		"channel":     deviceChannel,
		"requestId":   fmt.Sprintf("%d_%04d", now.UnixMilli(), rand.IntN(1000)),
	}
	if c.sess.MusicU != "" {
		header["MUSIC_U"] = c.sess.MusicU
	}
	if c.sess.NMTID != "" {
		header["NMTID"] = c.sess.NMTID
	}
	data["e_r"] = false // 不要求服务端加密响应体
	data["header"] = header
	form, err = eapi(apiPath, data)
	return form, cookieHeader(header), err
}

// cookieHeader 把头字段按键名排序拼成 Cookie 串。凭据 MUSIC_U 与会话标识 NMTID
// 因大写排在最前：实测空值字段（如空 appver）排在 MUSIC_U 之前时，interface
// 域名会认不出登录态。
func cookieHeader(h map[string]string) string {
	var b strings.Builder
	for i, k := range slices.Sorted(maps.Keys(h)) {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(h[k])
	}
	return b.String()
}

// absorb 并入服务端下发的凭据类 Cookie 并立即落盘。续期成功会换发新的 MUSIC_U，
// 新值必须马上保存，否则下次启动就是未登录态。
func (c *Client) absorb(setCookies []string) {
	if len(setCookies) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now, changed := time.Now(), false
	for _, raw := range setCookies {
		ck, err := http.ParseSetCookie(raw)
		if err != nil {
			continue
		}
		var dst *string
		switch ck.Name {
		case "MUSIC_U":
			dst = &c.sess.MusicU
		case "__csrf":
			dst = &c.sess.CSRF
		case "NMTID":
			dst = &c.sess.NMTID
		default:
			continue
		}
		value := ck.Value
		if ck.MaxAge < 0 {
			value = "" // 服务端清除（如退出登录）
		}
		if *dst == value {
			continue
		}
		if dst == &c.sess.MusicU && value != "" {
			c.sess.IssuedAt, c.sess.RenewCheckedAt = now, now // 登录或续期换发：一个间隔内不再续期
		}
		*dst = value
		changed = true
	}
	if changed {
		if err := saveSession(c.path, c.sess); err != nil {
			log.Printf("网易云: 保存登录会话失败: %v", err)
		}
	}
}
