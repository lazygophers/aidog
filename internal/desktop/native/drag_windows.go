//go:build windows && (amd64 || arm64)

package native

// File drags as Tauri takes them on Windows (wry 0.57.2, webview2/drag_drop.rs): WebView2 stops
// accepting external drops and every child window of the app window gets our IDropTarget. A page
// cannot do this itself: HTML5 drag events hide the file names until the drop.

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32   = windows.NewLazySystemDLL("ole32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	user32  = windows.NewLazySystemDLL("user32.dll")

	procRegisterDragDrop = ole32.NewProc("RegisterDragDrop")
	procRevokeDragDrop   = ole32.NewProc("RevokeDragDrop")
	procReleaseStgMedium = ole32.NewProc("ReleaseStgMedium")
	procDragQueryFileW   = shell32.NewProc("DragQueryFileW")
	procShellItemArray   = shell32.NewProc("SHCreateShellItemArrayFromDataObject")
	procScreenToClient   = user32.NewProc("ScreenToClient")

	iidIUnknown       = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIDropTarget    = windows.GUID{Data1: 0x122, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidController4    = windows.GUID{Data1: 0x97d418d5, Data2: 0xa426, Data3: 0x4e49, Data4: [8]byte{0xa1, 0x51, 0xe1, 0xa1, 0x0f, 0x32, 0x7d, 0x9e}}
	iidIShellItemList = windows.GUID{Data1: 0xb63ea76d, Data2: 0x1f85, Data3: 0x456f, Data4: [8]byte{0xa1, 0x9c, 0x48, 0x15, 0x9e, 0xfa, 0x85, 0x8b}}
)

// Vtable indices, from WebView2.h, objidl.h and shobjidl_core.h.
const (
	comQueryInterface    = 0
	comRelease           = 2
	putAllowExternalDrop = 37 // ICoreWebView2Controller4
	dataGetData          = 3  // IDataObject
	listGetCount         = 7  // IShellItemArray
	listGetItemAt        = 8
	itemGetDisplayName   = 5 // IShellItem

	sigdnFileSysPath = 0x80058000
	dropEffectNone   = 0
	dropEffectCopy   = 1
	invalidHWND      = 0x80040102 // DRAGDROP_E_INVALIDHWND
)

type com struct{ vtbl *[64]uintptr }

//go:uintptrescapes
func (o *com) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

// dropTarget is an IDropTarget: OLE reads vtbl, targets keeps it alive.
type dropTarget struct {
	vtbl   *[7]uintptr
	hwnd   windows.HWND
	valid  bool // the drag holds files
	effect uint32
}

var (
	dragFn   func(Drag)
	targets  = map[windows.HWND]*dropTarget{} // main thread only
	children []windows.HWND
	vtbl     *[7]uintptr
	enumProc uintptr
)

func initDrag() {
	enumProc = syscall.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		children = append(children, hwnd)
		return 1
	})
	vtbl = &[7]uintptr{
		syscall.NewCallback(func(t *dropTarget, iid *windows.GUID, out **dropTarget) uintptr {
			if *iid != iidIUnknown && *iid != iidIDropTarget {
				*out = nil
				return 0x80004002 // E_NOINTERFACE
			}
			*out = t
			return 0
		}),
		syscall.NewCallback(func(*dropTarget) uintptr { return 1 }), // AddRef: targets owns it
		syscall.NewCallback(func(*dropTarget) uintptr { return 1 }), // Release
		// DragEnter(data, keys, point, effect)
		syscall.NewCallback(func(t *dropTarget, data *com, _, pt uintptr, effect *uint32) uintptr {
			paths, ok := filePaths(data)
			t.valid, t.effect = ok, dropEffectNone
			if ok {
				t.effect = dropEffectCopy
				t.emit("enter", paths, pt)
			}
			*effect = t.effect
			return 0
		}),
		// DragOver(keys, point, effect)
		syscall.NewCallback(func(t *dropTarget, _, pt uintptr, effect *uint32) uintptr {
			if t.valid {
				t.emit("over", nil, pt)
			}
			*effect = t.effect
			return 0
		}),
		// DragLeave()
		syscall.NewCallback(func(t *dropTarget) uintptr {
			if t.valid {
				dragFn(Drag{Kind: "leave"})
			}
			return 0
		}),
		// Drop(data, keys, point, effect)
		syscall.NewCallback(func(t *dropTarget, data *com, _, pt uintptr, _ *uint32) uintptr {
			if t.valid {
				paths, _ := filePaths(data)
				t.emit("drop", paths, pt)
			}
			return 0
		}),
	}
}

// emit sends a drag at pt, a POINTL of the screen passed by value.
func (t *dropTarget) emit(kind string, paths []string, pt uintptr) {
	p := struct{ x, y int32 }{int32(uint32(pt)), int32(uint32(pt >> 32))}
	procScreenToClient.Call(uintptr(t.hwnd), uintptr(unsafe.Pointer(&p)))
	dragFn(Drag{Kind: kind, Paths: paths, X: float64(p.x), Y: float64(p.y)})
}

// filePaths lists the files of an IDataObject and reports whether it holds files.
func filePaths(data *com) ([]string, bool) {
	format := struct {
		format uint16
		device uintptr
		aspect uint32
		index  int32
		tymed  uint32
	}{format: 15 /* CF_HDROP */, aspect: 1, index: -1, tymed: 1 /* TYMED_HGLOBAL */}
	var medium struct {
		tymed   uint32
		handle  uintptr
		release uintptr
	}
	paths := []string{}
	if data.call(dataGetData, uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium))) == 0 {
		defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(&medium)))
		n, _, _ := procDragQueryFileW.Call(medium.handle, 0xFFFFFFFF, 0, 0)
		for i := range n {
			size, _, _ := procDragQueryFileW.Call(medium.handle, i, 0, 0)
			buf := make([]uint16, size+1)
			procDragQueryFileW.Call(medium.handle, i, uintptr(unsafe.Pointer(&buf[0])), size+1)
			paths = append(paths, windows.UTF16ToString(buf))
		}
		return paths, true
	}
	// Explorer cannot build CF_HDROP with a path of MAX_PATH or longer.
	var list *com
	if hr, _, _ := procShellItemArray.Call(uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&iidIShellItemList)), uintptr(unsafe.Pointer(&list))); hr != 0 || list == nil {
		return nil, false
	}
	defer list.call(comRelease)
	var n uint32
	list.call(listGetCount, uintptr(unsafe.Pointer(&n)))
	for i := range n {
		var item *com
		if list.call(listGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&item))) != 0 || item == nil {
			continue
		}
		var name *uint16
		if item.call(itemGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))) == 0 && name != nil {
			paths = append(paths, windows.UTF16PtrToString(name))
			windows.CoTaskMemFree(unsafe.Pointer(name))
		}
		item.call(comRelease)
	}
	return paths, len(paths) > 0
}

// HookWindowDrag reports files dragged over the web view of an app window. It needs OLE, which
// MyGo initializes, and runs on the main thread; hooking a window again is harmless. false leaves
// the web view as it was.
func HookWindowDrag(window, controller uintptr, fn func(Drag)) bool {
	if window == 0 || controller == 0 {
		return false
	}
	if vtbl == nil {
		initDrag()
	}
	dragFn = fn
	ctl := *(**com)(unsafe.Pointer(&controller))
	var ctl4 *com
	if ctl.call(comQueryInterface, uintptr(unsafe.Pointer(&iidController4)), uintptr(unsafe.Pointer(&ctl4))) != 0 || ctl4 == nil {
		return false // a WebView2 runtime without AllowExternalDrop
	}
	defer ctl4.call(comRelease)
	if ctl4.call(putAllowExternalDrop, 0) != 0 {
		return false
	}
	for hwnd := range targets {
		if !windows.IsWindow(hwnd) {
			delete(targets, hwnd)
		}
	}
	children = children[:0]
	windows.EnumChildWindows(windows.HWND(window), enumProc, nil)
	hooked := false
	for _, hwnd := range children {
		if hr, _, _ := procRevokeDragDrop.Call(uintptr(hwnd)); uint32(hr) == invalidHWND {
			continue
		}
		t := targets[hwnd]
		if t == nil {
			t = &dropTarget{vtbl: vtbl, hwnd: hwnd}
			targets[hwnd] = t
		}
		if hr, _, _ := procRegisterDragDrop.Call(uintptr(hwnd), uintptr(unsafe.Pointer(t))); hr == 0 {
			hooked = true
		}
	}
	if !hooked {
		ctl4.call(putAllowExternalDrop, 1)
	}
	return hooked
}
