package glfw

/*
#cgo LDFLAGS: -lcomctl32 -lole32 -luuid
#define COBJMACROS
#include <windows.h>
#include <commctrl.h>
#include <shobjidl.h>

// All calls run on the window thread. The subclass receives the latest busy
// flag. A window property lets the setter check readiness without calling
// GetWindowSubclass, which needs a Common Controls v6 manifest to load.
static UINT taskbarCreated;
static const WCHAR taskbarReady[] = L"EZ.TaskbarReady";

static void paintTaskbar(HWND window, DWORD_PTR working) {
	HRESULT hr = CoInitializeEx(NULL, COINIT_APARTMENTTHREADED);
	if (FAILED(hr) && hr != RPC_E_CHANGED_MODE) return;
	ITaskbarList3 *list = NULL;
	if (SUCCEEDED(CoCreateInstance(&CLSID_TaskbarList, NULL, CLSCTX_INPROC_SERVER,
	                               &IID_ITaskbarList3, (void **)&list))) {
		if (SUCCEEDED(ITaskbarList3_HrInit(list))) {
			ITaskbarList3_SetProgressState(list, window,
				working ? TBPF_INDETERMINATE : TBPF_NOPROGRESS);
		}
		ITaskbarList3_Release(list);
	}
	if (SUCCEEDED(hr)) CoUninitialize();
}

static LRESULT CALLBACK taskbarProc(HWND window, UINT msg, WPARAM w, LPARAM l,
                                     UINT_PTR id, DWORD_PTR working) {
	if (msg == taskbarCreated) {
		// The taskbar button can arrive after work starts, or be recreated
		// when Explorer restarts. Only now can it be painted.
		if (SetPropW(window, taskbarReady, (HANDLE)1) && working)
			paintTaskbar(window, working);
	} else if (msg == WM_NCDESTROY) {
		RemovePropW(window, taskbarReady);
		RemoveWindowSubclass(window, taskbarProc, id);
	}
	return DefSubclassProc(window, msg, w, l);
}

static void setTaskbar(void *handle, int working) {
	HWND window = (HWND)handle;
	if (!taskbarCreated) taskbarCreated = RegisterWindowMessageW(L"TaskbarButtonCreated");
	if (!taskbarCreated) return;
	if (SetWindowSubclass(window, taskbarProc, 1, working) && GetPropW(window, taskbarReady))
		paintTaskbar(window, working);
}
*/
import "C"

import "unsafe"

// WorklogTaskbar is first called before Show so the window hears Windows
// announcing its taskbar button. Later calls change only the busy state.
func (w *window) WorklogTaskbar(working bool) {
	w.runOnMainWhenCreated(func() {
		if v := w.view(); v != nil {
			var flag C.int
			if working {
				flag = 1
			}
			C.setTaskbar(unsafe.Pointer(v.GetWin32Window()), flag)
		}
	})
}
