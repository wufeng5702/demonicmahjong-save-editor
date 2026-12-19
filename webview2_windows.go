package main

import (
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// WebView2 Evergreen 运行时的客户端状态键，按 Stable、Beta、Dev、Canary 排列。
var webView2ClientIDs = []string{
	"{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}",
	"{2CD8A007-E189-409D-A2C8-9AF4EF3C72AA}",
	"{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}",
	"{65C35B14-6C1D-4122-AC46-7148CC9D6497}",
}

const webView2DownloadURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

// webView2RuntimePath 返回指定客户端登记的运行时目录。查找方式与 Wails 一致。
func webView2RuntimePath(root registry.Key, clientID string) (string, bool) {
	key, err := registry.OpenKey(root, `Software\Microsoft\EdgeUpdate\ClientState\`+clientID, registry.READ|registry.WOW64_32KEY)
	if err != nil {
		return "", false
	}
	defer key.Close()
	path, _, err := key.GetStringValue("EBWebView")
	if err != nil || path == "" {
		return "", false
	}
	return path, true
}

func webView2Installed() bool {
	for _, id := range webView2ClientIDs {
		for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
			if _, ok := webView2RuntimePath(root, id); ok {
				return true
			}
		}
	}
	return false
}

// ensureWebView2 在缺少 WebView2 运行时（此时程序无法创建窗口）时提示用户下载安装。
func ensureWebView2() {
	if webView2Installed() {
		return
	}
	message, _ := windows.UTF16PtrFromString("未检测到 Microsoft Edge WebView2 运行时，程序无法启动。\n\n是否现在下载并安装？安装完成后请重新运行本程序。")
	title, _ := windows.UTF16PtrFromString("我在地府打麻将 · 存档编辑器")
	box := windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
	const mbYesNo, mbIconWarning, idYes = 0x4, 0x30, 6
	answer, _, _ := box.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), mbYesNo|mbIconWarning)
	if answer == idYes {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", webView2DownloadURL).Start()
	}
	os.Exit(1)
}
