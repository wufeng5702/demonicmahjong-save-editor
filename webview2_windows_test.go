package main

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestWebView2RuntimePath(t *testing.T) {
	if _, ok := webView2RuntimePath(registry.LOCAL_MACHINE, "{00000000-0000-0000-0000-000000000000}"); ok {
		t.Fatal("不存在的 WebView2 客户端不应被判定为已安装")
	}
}
