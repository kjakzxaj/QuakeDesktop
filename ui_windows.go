//go:build windows

package main

import (
	_ "embed"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

//go:embed assets/icon.ico
var iconBytes []byte

func openUI(url string) error {
	small, large := loadWindowIcons()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  webviewDataPath(),
		WindowOptions: webview2.WindowOptions{
			Title:  "Quake 桌面端",
			Width:  1100,
			Height: 720,
			IconId: idiApplication,
			Center: true,
		},
	})
	if w == nil {
		return fallbackBrowser(url, small, large)
	}
	defer w.Destroy()
	if hwnd := windows.Handle(uintptr(w.Window())); hwnd != 0 {
		applyWindowIcons(hwnd, small, large)
	}
	w.SetSize(1100, 720, webview2.HintNone)
	w.Navigate(url)
	w.Run()
	return nil
}

func webviewDataPath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(base, "QuakeDesktop", "webview")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func fallbackBrowser(url string, small, large windows.Handle) error {
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	return runFallbackWindow(url, small, large)
}

func fatalError(title, msg string) {
	_, _ = windows.MessageBox(0, windows.StringToUTF16Ptr(msg), windows.StringToUTF16Ptr(title), windows.MB_OK|windows.MB_ICONERROR)
}

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	kernel32                     = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassEx          = user32.NewProc("RegisterClassExW")
	procCreateWindowEx           = user32.NewProc("CreateWindowExW")
	procDefWindowProc            = user32.NewProc("DefWindowProcW")
	procShowWindow               = user32.NewProc("ShowWindow")
	procUpdateWindow             = user32.NewProc("UpdateWindow")
	procGetMessage               = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessage          = user32.NewProc("DispatchMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procLoadCursor               = user32.NewProc("LoadCursorW")
	procGetModuleHandle          = kernel32.NewProc("GetModuleHandleW")
	procLoadImage                = user32.NewProc("LoadImageW")
	procSendMessage              = user32.NewProc("SendMessageW")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
)

const (
	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	swShow             = 5
	wmDestroy          = 0x0002
	wmSetIcon          = 0x0080
	colorWindow        = 5
	idiApplication     = 32512
	imageIcon          = 1
	iconSmall          = 0
	iconBig            = 1
	smCxSmIcon         = 49
	smCxIcon           = 11
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type point struct{ X, Y int32 }

type msg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

func loadWindowIcons() (small, large windows.Handle) {
	instance, _, _ := procGetModuleHandle.Call(0)
	sm, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	lg, _, _ := procGetSystemMetrics.Call(smCxIcon)
	if sm <= 0 {
		sm = 16
	}
	if lg <= 0 {
		lg = 32
	}
	small = loadImageIcon(instance, idiApplication, int(sm), int(sm))
	large = loadImageIcon(instance, idiApplication, int(lg), int(lg))
	if small == 0 {
		small = createIconFromICO(iconBytes, int(sm))
	}
	if large == 0 {
		large = createIconFromICO(iconBytes, int(lg))
	}
	return
}

func loadImageIcon(instance uintptr, id, cx, cy int) windows.Handle {
	h, _, _ := procLoadImage.Call(instance, uintptr(id), imageIcon, uintptr(cx), uintptr(cy), 0)
	return windows.Handle(h)
}

func applyWindowIcons(hwnd, small, large windows.Handle) {
	if hwnd == 0 {
		return
	}
	if small != 0 {
		procSendMessage.Call(uintptr(hwnd), wmSetIcon, iconSmall, uintptr(small))
	}
	if large != 0 {
		procSendMessage.Call(uintptr(hwnd), wmSetIcon, iconBig, uintptr(large))
	}
}

func createIconFromICO(data []byte, want int) windows.Handle {
	img, ok := pickICOImage(data, want)
	if !ok {
		return 0
	}
	h, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&img[0])),
		uintptr(len(img)),
		1,
		0x00030000,
		uintptr(want),
		uintptr(want),
		0,
	)
	return windows.Handle(h)
}

func pickICOImage(data []byte, want int) ([]byte, bool) {
	if len(data) < 6 {
		return nil, false
	}
	if binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil, false
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	bestOff, bestSize, bestScore := 0, 0, int(^uint(0)>>1)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(data) {
			return nil, false
		}
		w := int(data[off])
		if w == 0 {
			w = 256
		}
		size := int(binary.LittleEndian.Uint32(data[off+8 : off+12]))
		imgOff := int(binary.LittleEndian.Uint32(data[off+12 : off+16]))
		score := w - want
		if score < 0 {
			score = -score + 1000
		}
		if score < bestScore && imgOff >= 0 && imgOff+size <= len(data) && size > 0 {
			bestScore = score
			bestOff = imgOff
			bestSize = size
		}
	}
	if bestSize == 0 {
		return nil, false
	}
	return data[bestOff : bestOff+bestSize], true
}

func runFallbackWindow(url string, small, large windows.Handle) error {
	className, _ := windows.UTF16PtrFromString("QuakeDesktopFallback")
	title, _ := windows.UTF16PtrFromString("Quake 桌面端")
	instance, _, _ := procGetModuleHandle.Call(0)
	cursor, _, _ := procLoadCursor.Call(0, uintptr(idiApplication))

	wc := wndClassEx{
		Size:       uint32(unsafe.Sizeof(wndClassEx{})),
		WndProc:    syscall.NewCallback(fallbackWndProc),
		Instance:   windows.Handle(instance),
		Icon:       large,
		IconSm:     small,
		Cursor:     windows.Handle(cursor),
		Background: colorWindow + 1,
		ClassName:  className,
	}
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowEx.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow,
		cwUseDefault, cwUseDefault, 560, 240,
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		_, _ = windows.MessageBox(
			0,
			windows.StringToUTF16Ptr("未检测到 WebView2 运行时，已尝试用浏览器打开：\n"+url+"\n\n可从 Microsoft 安装 Edge WebView2 Runtime 后重新启动。关闭本对话框将退出程序。"),
			windows.StringToUTF16Ptr("Quake 桌面端"),
			windows.MB_OK|windows.MB_ICONINFORMATION,
		)
		return nil
	}
	applyWindowIcons(windows.Handle(hwnd), small, large)
	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)
	_, _ = windows.MessageBox(
		windows.HWND(hwnd),
		windows.StringToUTF16Ptr("未检测到 Microsoft Edge WebView2，已在默认浏览器中打开界面。\n关闭本窗口将退出程序。\n\n"+url),
		windows.StringToUTF16Ptr("Quake 桌面端"),
		windows.MB_OK|windows.MB_ICONINFORMATION,
	)

	var m msg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func fallbackWndProc(hwnd, msgu, wparam, lparam uintptr) uintptr {
	if msgu == wmDestroy {
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msgu, wparam, lparam)
	return r
}
