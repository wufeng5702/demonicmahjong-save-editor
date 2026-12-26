package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/wufeng5702/demonicmahjong-save-editor/internal/editor"
	"golang.org/x/sys/windows"
)

const appTitle = "我在地府打麻将 · 存档编辑器"

type openFileName struct {
	structSize       uint32
	owner            windows.Handle
	instance         windows.Handle
	filter           *uint16
	customFilter     *uint16
	maxCustomFilter  uint32
	filterIndex      uint32
	file             *uint16
	maxFile          uint32
	fileTitle        *uint16
	maxFileTitle     uint32
	initialDir       *uint16
	title            *uint16
	flags            uint32
	fileOffset       uint16
	fileExtension    uint16
	defaultExtension *uint16
	customData       uintptr
	hook             uintptr
	templateName     *uint16
	reserved         unsafe.Pointer
	reserved2        uint32
	flagsEx          uint32
}

func chooseCatalogFile() string {
	filter := []uint16{}
	for _, part := range []string{"图鉴数据 (*.json)", "*.json", "所有文件 (*.*)", "*.*"} {
		text, _ := windows.UTF16FromString(part)
		filter = append(filter, text...)
	}
	filter = append(filter, 0)
	file := make([]uint16, 4096)
	title, _ := windows.UTF16PtrFromString("选择本地图鉴 data.json")
	extension, _ := windows.UTF16PtrFromString("json")
	ofn := openFileName{
		structSize:       uint32(unsafe.Sizeof(openFileName{})),
		filter:           &filter[0],
		filterIndex:      1,
		file:             &file[0],
		maxFile:          uint32(len(file)),
		title:            title,
		flags:            0x00000004 | 0x00000008 | 0x00000800 | 0x00001000,
		defaultExtension: extension,
	}
	ok, _, _ := windows.NewLazySystemDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&ofn)))
	runtime.KeepAlive(filter)
	runtime.KeepAlive(file)
	runtime.KeepAlive(title)
	runtime.KeepAlive(extension)
	if ok == 0 {
		return ""
	}
	return windows.UTF16ToString(file)
}

func chooseLocalCatalog(cache string, cause error) (*editor.Catalog, error) {
	message := "无法取得在线图鉴，也没有找到可用的离线图鉴。\n\n" +
		"是否选择本地 data.json？\n" +
		"可用浏览器打开 " + website + "/data.json 下载后选择。\n\n" +
		"原始错误：" + cause.Error()
	if messageBox(appTitle, message, 0x1|0x40) != 1 {
		return nil, cause
	}
	for {
		path := chooseCatalogFile()
		if path == "" {
			return nil, cause
		}
		raw, err := os.ReadFile(path)
		if err == nil {
			var catalog *editor.Catalog
			if catalog, err = editor.ParseCatalog(raw); err == nil {
				_ = writeCache(filepath.Join(cache, "data.json"), raw)
				return catalog, nil
			}
		}
		messageBox(appTitle, fmt.Sprintf("无法读取所选图鉴：\n%v\n\n请重新选择有效的 data.json。", err), 0x10)
	}
}
