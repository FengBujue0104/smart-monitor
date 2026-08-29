package ui

import (
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WriteText 把 s 写入剪贴板（CF_UNICODETEXT）。失败返回 err。
func WriteText(s string) error {
	p, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	const (
		MEM_COMMIT     = 0x1000
		MEM_RELEASE    = 0x8000
		GMEM_MOVEABLE  = 0x0002
		CF_UNICODETEXT = 13
	)

	user32 := windows.NewLazySystemDLL("user32.dll")
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")

	open := user32.NewProc("OpenClipboard")
	empty := user32.NewProc("EmptyClipboard")
	set := user32.NewProc("SetClipboardData")
	close := user32.NewProc("CloseClipboard")
	galloc := kernel32.NewProc("GlobalAlloc")
	gloc := kernel32.NewProc("GlobalLock")
	gunloc := kernel32.NewProc("GlobalUnlock")
	gfree := kernel32.NewProc("GlobalFree")

	// OpenClipboard 会被其他程序短暂占用（剪贴板监听器、输入法等），
	// 单次调用常见瞬时失败；重试几次覆盖典型抖动窗口。
	var ret uintptr
	var openErr error
	for attempt := 0; attempt < 5; attempt++ {
		ret, _, openErr = open.Call(0)
		if ret != 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if ret == 0 {
		return clipboardCallError(openErr)
	}
	defer close.Call(0)

	if r, _, callErr := empty.Call(0); r == 0 {
		return clipboardCallError(callErr)
	}

	size := uintptr(len(p) * 2)
	h, _, err := galloc.Call(GMEM_MOVEABLE, size)
	if h == 0 {
		return clipboardCallError(err)
	}
	lp, _, lockErr := gloc.Call(h)
	if lp == 0 {
		gfree.Call(h)
		return clipboardCallError(lockErr)
	}
	// 通过 Win32 内存复制函数写入 GlobalLock 返回的地址，避免把外部地址伪装成 Go slice。
	moveMemory := kernel32.NewProc("RtlMoveMemory")
	moveMemory.Call(lp, uintptr(unsafe.Pointer(&p[0])), size)
	gunloc.Call(h)
	r, _, setErr := set.Call(CF_UNICODETEXT, h)
	if r == 0 {
		gfree.Call(h)
		return clipboardCallError(setErr)
	}
	// SetClipboardData 后系统拥有 h，不要再次 GlobalFree
	return nil
}

func clipboardCallError(err error) error {
	if err == nil || err == syscall.Errno(0) {
		return syscall.EINVAL
	}
	return err
}
