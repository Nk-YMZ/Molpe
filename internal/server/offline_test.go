package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"molpe/internal/library"
	"molpe/internal/netease"
)

// 连通性被动判定：接口请求传输失败后快照标记离线，任一请求成功后清除；有凭据但确认
// 请求失败时（如断网启动），歌单列表把在线部分的不可用说成「网络不可用」而非「未登录」。
func TestOfflineState(t *testing.T) {
	s := qualityServer(t)
	s.results = make(chan any, 4)
	s.library = library.New(nil)
	s.account, s.checked = &netease.Account{ID: 1}, true

	// 入口直接断开连接：请求在传输层失败，不产生业务状态。
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer dead.Close()
	s.client.SetEndpoints([]string{dead.URL})
	s.handleGetPlaylists(1)
	res := (<-s.results).(playlistsResult)
	if res.err == nil || !s.client.Offline() {
		t.Fatalf("传输失败后应标记离线: err=%v offline=%v", res.err, s.client.Offline())
	}
	s.handleResult(res)
	if !s.state().Offline {
		t.Fatal("快照应带上离线标记")
	}
	s.account = nil // 断网启动：账号未经确认
	s.handleGetPlaylists(2)
	if res := (<-s.results).(playlistsResult); !errors.Is(res.err, errOffline) {
		t.Fatalf("离线时应说网络不可用而不是未登录: %v", res.err)
	}

	// 网络恢复：任一请求成功即清除标记，原因变回「未登录」。
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer ok.Close()
	s.client.SetEndpoints([]string{ok.URL})
	if _, err := s.client.UserPlaylists(1); err != nil {
		t.Fatal(err)
	}
	s.handleGetPlaylists(3)
	res = (<-s.results).(playlistsResult)
	s.handleResult(res)
	if s.client.Offline() || s.state().Offline || !errors.Is(res.err, errNotLoggedIn) {
		t.Fatalf("成功后应清除离线标记并回到未登录: offline=%v err=%v", s.client.Offline(), res.err)
	}
}
