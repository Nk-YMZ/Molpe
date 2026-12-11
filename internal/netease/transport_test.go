package netease

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// staleServer 对每条连接的第一个请求正常应答（keep-alive），之后的请求永不应答，
// 用来模拟网络变化后已经失效、但本地还不知道的连接。
type staleServer struct {
	ln    net.Listener
	conns chan struct{} // 每接受一条连接通知一次
	hold  chan struct{} // 关闭时放开所有挂住的连接
}

func newStaleServer(t *testing.T) *staleServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &staleServer{ln: ln, conns: make(chan struct{}, 16), hold: make(chan struct{})}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.conns <- struct{}{}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				body := `{"code":200,"playlist":[]}`
				for i := 0; ; i++ {
					req, err := http.ReadRequest(br)
					if err != nil {
						return
					}
					_, _ = io.Copy(io.Discard, req.Body)
					if i > 0 {
						<-s.hold // 这条连接已"失效"：挂着不应答，直到测试结束
						return
					}
					fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
				}
			}(c)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		close(s.hold)
	})
	return s
}

// 空闲超过保留时间的连接不再复用：否则网络变化后的第一次请求会排在失效连接上等到超时。
func TestIdleConnectionNotReused(t *testing.T) {
	srv := newStaleServer(t)
	c, _ := newClient(t, true)
	c.SetEndpoints([]string{"http://" + srv.ln.Addr().String()})
	if _, err := c.UserPlaylists(1); err != nil {
		t.Fatal(err)
	}
	<-srv.conns
	time.Sleep(idleConnTimeout + time.Second)
	start := time.Now()
	if _, err := c.UserPlaylists(1); err != nil || time.Since(start) > 2*time.Second {
		t.Fatalf("空闲超过保留时间后应新建连接并立刻成功: err=%v 耗时 %v", err, time.Since(start))
	}
	select {
	case <-srv.conns:
	case <-time.After(time.Second):
		t.Fatal("第二次请求应新建连接")
	}
}

// stopsAfterSecondHost 断言：四个入口都拿不到响应时，在第二个入口后停止（最终错误是
// 第二个入口的，第四个没被尝试）并标记离线。
func stopsAfterSecondHost(t *testing.T, hosts []string) {
	t.Helper()
	c, _ := newClient(t, true)
	c.SetEndpoints(hosts)
	_, err := c.UserPlaylists(1)
	if err == nil || !strings.Contains(err.Error(), hosts[1]) || strings.Contains(err.Error(), hosts[3]) {
		t.Fatalf("应在第二个入口后停止: %v", err)
	}
	if !c.Offline() {
		t.Fatal("应标记离线")
	}
}

// closingListener 返回一个监听地址，每个接入的连接被立刻关闭：客户端看到 EOF 或复位
// （经本地代理出网时断网的典型表现）。
func closingListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return "http://" + ln.Addr().String()
}

// 连续两个入口连响应都没拿到即判定本机不通，不再试剩下的入口：拒绝连接与直接关闭两种表现。
func TestStopAfterTwoUnreachable(t *testing.T) {
	refused := make([]string, 4)
	for i := range refused {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		refused[i] = "http://" + ln.Addr().String()
		ln.Close()
	}
	stopsAfterSecondHost(t, refused)

	closed := make([]string, 4)
	for i := range closed {
		closed[i] = closingListener(t)
	}
	stopsAfterSecondHost(t, closed)
}

// 入口自身的问题（拿到了网关错误页）不算本机不通，照常顺延到下一个入口。
func TestServerSideFailureFailsOver(t *testing.T) {
	c, rec := newClient(t, true, replyStatus(502, "<html>bad gateway</html>"), replyJSON(`{"code":200,"playlist":[]}`))
	ps, err := c.UserPlaylists(1)
	if err != nil || len(ps) != 0 || len(rec.hits) != 2 || c.Offline() {
		t.Fatalf("网关错误应顺延到下一个入口并成功: ps=%v err=%v hits=%+v offline=%v", ps, err, rec.hits, c.Offline())
	}
}
