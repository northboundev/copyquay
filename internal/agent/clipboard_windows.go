package agent

import (
	"errors"
	"image"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"unsafe"

	"github.com/atotto/clipboard"
)

const (
	unicodeTextFormat = 13
	fileDropFormat    = 15      // CF_HDROP
	windowsReadLimit  = 1 << 20 // UTF-16 code units, matching atotto's read cap.
)

var (
	user32                     = syscall.NewLazyDLL("user32.dll")
	openClipboard              = user32.NewProc("OpenClipboard")
	closeClipboard             = user32.NewProc("CloseClipboard")
	getClipboardData           = user32.NewProc("GetClipboardData")
	getClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	isClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	enumClipboardFormats       = user32.NewProc("EnumClipboardFormats")
	registerClipboardFormat    = user32.NewProc("RegisterClipboardFormatW")
	createWindow               = user32.NewProc("CreateWindowExW")
	destroyWindow              = user32.NewProc("DestroyWindow")
	emptyClipboard             = user32.NewProc("EmptyClipboard")
	setClipboardData           = user32.NewProc("SetClipboardData")
	getForegroundWindow        = user32.NewProc("GetForegroundWindow")
	getWindowThreadProcessID   = user32.NewProc("GetWindowThreadProcessId")

	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	globalLock            = kernel32.NewProc("GlobalLock")
	globalSize            = kernel32.NewProc("GlobalSize")
	globalUnlock          = kernel32.NewProc("GlobalUnlock")
	copyMemory            = kernel32.NewProc("RtlMoveMemory")
	globalAlloc           = kernel32.NewProc("GlobalAlloc")
	globalFree            = kernel32.NewProc("GlobalFree")
	openProcess           = kernel32.NewProc("OpenProcess")
	closeHandle           = kernel32.NewProc("CloseHandle")
	queryProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
)

type systemClipboard struct {
	sequence uintptr
	cached   Content
	readErr  error
}

type windowsContent struct {
	Content
	dib []byte
}

func (c *systemClipboard) Read() (Content, error) {
	before, _, _ := getClipboardSequenceNumber.Call()
	if before != 0 && before == c.sequence {
		return c.cached, c.readErr
	}
	raw, err := readWindowsClipboard()
	snapshot, _, _ := getClipboardSequenceNumber.Call()
	// Decode and compress outside the Win32 clipboard lock. A large bitmap
	// can take appreciable time and repeat unchanged across many polls.
	if err == nil && len(raw.dib) != 0 {
		var bitmap *image.NRGBA
		bitmap, err = decodeDIB(raw.dib)
		if err == nil {
			raw.image, err = encodePNG(bitmap)
		}
	}
	after, _, _ := getClipboardSequenceNumber.Call()
	if snapshot != after {
		return Content{}, errors.New("clipboard changed during read")
	}
	raw.seq = uint64(after)
	if after != 0 && before == after &&
		(err == nil || err == errLargeImage || err == errInvalidImage ||
			err == errLargeClipboard || err == errSensitiveClipboard) {
		c.sequence, c.cached, c.readErr = after, raw.Content, err
	}
	return raw.Content, err
}

func readWindowsClipboard() (windowsContent, error) {
	// Read and inspect the same clipboard contents while holding the Win32 lock.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if opened, _, err := openClipboard.Call(0); opened == 0 {
		return windowsContent{}, err
	}
	defer closeClipboard.Call()
	if err := checkWindowsClipboardTypes(); err != nil {
		return windowsContent{}, err
	}
	pngFormat, err := windowsClipboardFormat("PNG")
	if err != nil {
		return windowsContent{}, err
	}
	jpegFormat, err := windowsClipboardFormat("JFIF")
	if err != nil {
		return windowsContent{}, err
	}
	// Explorer offers an icon bitmap next to copied files. That is not an image copy.
	imageAvailable := !formatAvailable(fileDropFormat) &&
		(formatAvailable(pngFormat) || formatAvailable(jpegFormat) ||
			formatAvailable(dibV5Format) || formatAvailable(dibFormat))
	if formatAvailable(unicodeTextFormat) {
		// Spreadsheets and word processors offer a bitmap next to the text.
		text, err := readClipboardText()
		if err != nil || !imageAvailable || !preferImage(text) {
			return windowsContent{Content: Content{text: text}}, err
		}
	}
	if !imageAvailable {
		return windowsContent{}, nil
	}
	if formatAvailable(pngFormat) {
		// GlobalSize can include alignment padding, which is not part of the PNG.
		data, err := clipboardBytes(pngFormat, maxImageBytes+64)
		return windowsContent{Content: Content{image: trimPNG(data)}}, err
	}
	if formatAvailable(jpegFormat) {
		data, err := clipboardBytes(jpegFormat, maxImageBytes)
		return windowsContent{Content: Content{image: data}}, err
	}
	if format := preferredDIBFormat(clipboardFormatOrder()); format != 0 {
		data, err := clipboardBytes(format, maxDIBBytes)
		return windowsContent{dib: data}, err
	}
	return windowsContent{}, nil
}

func readClipboardText() (string, error) {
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

// clipboardFormatOrder lists the available formats. Windows enumerates the
// formats an application placed before the ones it synthesizes.
func clipboardFormatOrder() []uintptr {
	var order []uintptr
	for format := uintptr(0); len(order) < 1024; {
		next, _, _ := enumClipboardFormats.Call(format)
		if next == 0 {
			break
		}
		order = append(order, next)
		format = next
	}
	return order
}

func windowsClipboardFormat(name string) (uintptr, error) {
	wide, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	format, _, err := registerClipboardFormat.Call(uintptr(unsafe.Pointer(wide)))
	if format == 0 {
		return 0, err
	}
	return format, nil
}

func clipboardBytes(format uintptr, limit int) ([]byte, error) {
	handle, size, err := clipboardData(format)
	if err != nil {
		return nil, err
	}
	if size > uintptr(limit) {
		return nil, errLargeImage
	}
	if size == 0 {
		return nil, errInvalidImage
	}
	data := make([]byte, size)
	if err := copyClipboardMemory(handle, unsafe.Pointer(&data[0]), size); err != nil {
		return nil, err
	}
	return data, nil
}

func (*systemClipboard) Write(content Content) error {
	if len(content.image) == 0 {
		return clipboard.WriteAll(content.text)
	}
	dib, err := pngDIB(content.image)
	if err != nil {
		return err
	}
	pngFormat, err := windowsClipboardFormat("PNG")
	if err != nil {
		return err
	}
	pngHandle, err := allocateClipboardBytes(content.image)
	if err != nil {
		return err
	}
	defer func() {
		if pngHandle != 0 {
			globalFree.Call(pngHandle)
		}
	}()
	dibHandle, err := allocateClipboardBytes(dib)
	if err != nil {
		return err
	}
	defer func() {
		if dibHandle != 0 {
			globalFree.Call(dibHandle)
		}
	}()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := syscall.UTF16PtrFromString("Static")
	const messageOnlyWindow = ^uintptr(2) // HWND_MESSAGE
	window, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, messageOnlyWindow, 0, 0, 0)
	if window == 0 {
		return err
	}
	defer destroyWindow.Call(window)
	if opened, _, err := openClipboard.Call(window); opened == 0 {
		return err
	}
	defer closeClipboard.Call()
	if emptied, _, err := emptyClipboard.Call(); emptied == 0 {
		return err
	}
	if written, _, err := setClipboardData.Call(pngFormat, pngHandle); written == 0 {
		return err
	}
	pngHandle = 0 // The clipboard owns the memory after SetClipboardData.
	if written, _, _ := setClipboardData.Call(dibV5Format, dibHandle); written != 0 {
		dibHandle = 0
	}
	return nil
}

func allocateClipboardBytes(data []byte) (uintptr, error) {
	const gmemMoveable = 2
	handle, _, err := globalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if handle == 0 {
		return 0, err
	}
	ptr, _, err := globalLock.Call(handle)
	if ptr == 0 {
		globalFree.Call(handle)
		return 0, err
	}
	copyMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	runtime.KeepAlive(data)
	globalUnlock.Call(handle)
	return handle, nil
}

func focusedApps() ([]string, error) {
	window, _, _ := getForegroundWindow.Call()
	if window == 0 {
		return nil, errors.New("focused window unavailable")
	}
	var pid uint32
	if thread, _, err := getWindowThreadProcessID.Call(window, uintptr(unsafe.Pointer(&pid))); thread == 0 || pid == 0 {
		return nil, err
	}
	const queryLimitedInformation = 0x1000
	handle, _, err := openProcess.Call(queryLimitedInformation, 0, uintptr(pid))
	if handle == 0 {
		return nil, err
	}
	defer closeHandle.Call(handle)
	name := make([]uint16, 32768)
	size := uint32(len(name))
	if found, _, err := queryProcessImageName.Call(handle, 0, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size))); found == 0 {
		return nil, err
	}
	return []string{filepath.Base(syscall.UTF16ToString(name[:size]))}, nil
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
		{name: "CanUploadToCloudClipboard", checkValue: true},
	} {
		format, err := windowsClipboardFormat(marker.name)
		if err != nil {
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
