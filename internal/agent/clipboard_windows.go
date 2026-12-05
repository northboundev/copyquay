package agent

import (
	"errors"
	"runtime"
	"slices"
	"syscall"
	"unsafe"
)

const (
	unicodeTextFormat = 13
	windowsReadLimit  = 1 << 20 // UTF-16 code units, matching atotto's read cap.
)

var (
	user32                     = syscall.NewLazyDLL("user32.dll")
	openClipboard              = user32.NewProc("OpenClipboard")
	closeClipboard             = user32.NewProc("CloseClipboard")
	getClipboardData           = user32.NewProc("GetClipboardData")
	isClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	registerClipboardFormat    = user32.NewProc("RegisterClipboardFormatW")

	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	globalLock   = kernel32.NewProc("GlobalLock")
	globalSize   = kernel32.NewProc("GlobalSize")
	globalUnlock = kernel32.NewProc("GlobalUnlock")
	copyMemory   = kernel32.NewProc("RtlMoveMemory")
)

func (systemClipboard) Read() (string, error) {
	// Read and inspect the same clipboard contents while holding the Win32 lock.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if opened, _, err := openClipboard.Call(0); opened == 0 {
		return "", err
	}
	defer closeClipboard.Call()
	if !formatAvailable(unicodeTextFormat) {
		return "", nil
	}
	if err := checkWindowsClipboardTypes(); err != nil {
		return "", err
	}

	handle, size, err := clipboardData(unicodeTextFormat)
	if err != nil {
		return "", err
	}
	data := make([]uint16, min(size/2, windowsReadLimit))
	if len(data) == 0 {
		return "", nil
	}
	if err := copyClipboardMemory(handle, unsafe.Pointer(&data[0]), uintptr(len(data)*2)); err != nil {
		return "", err
	}
	return readWindowsText(data)
}

func readWindowsText(data []uint16) (string, error) {
	if len(data) == windowsReadLimit && !slices.Contains(data, 0) {
		return "", errLargeClipboard
	}
	return syscall.UTF16ToString(data), nil
}

func formatAvailable(format uintptr) bool {
	available, _, _ := isClipboardFormatAvailable.Call(format)
	return available != 0
}

func checkWindowsClipboardTypes() error {
	for _, marker := range []struct {
		name       string
		checkValue bool
	}{
		{name: "ExcludeClipboardContentFromMonitorProcessing"},
		{name: "Clipboard Viewer Ignore"},
		{name: "CanIncludeInClipboardHistory", checkValue: true},
	} {
		name, _ := syscall.UTF16PtrFromString(marker.name)
		format, _, err := registerClipboardFormat.Call(uintptr(unsafe.Pointer(name)))
		if format == 0 {
			return err
		}
		if !formatAvailable(format) {
			continue
		}
		if !marker.checkValue {
			return errSensitiveClipboard
		}
		handle, size, err := clipboardData(format)
		if err != nil || size < 4 {
			return errSensitiveClipboard
		}
		var value uint32
		if copyClipboardMemory(handle, unsafe.Pointer(&value), 4) != nil || value == 0 {
			return errSensitiveClipboard
		}
	}
	return nil
}

func clipboardData(format uintptr) (handle, size uintptr, err error) {
	handle, _, err = getClipboardData.Call(format)
	if handle == 0 {
		return 0, 0, err
	}
	size, _, err = globalSize.Call(handle)
	if size == 0 && !errors.Is(err, syscall.Errno(0)) {
		return 0, 0, err
	}
	return handle, size, nil
}

func copyClipboardMemory(handle uintptr, dst unsafe.Pointer, size uintptr) error {
	ptr, _, err := globalLock.Call(handle)
	if ptr == 0 {
		return err
	}
	copyMemory.Call(uintptr(dst), ptr, size)
	runtime.KeepAlive(dst)
	// GlobalUnlock returns zero when the last lock is released successfully.
	globalUnlock.Call(handle)
	return nil
}
