//go:build windows

package opentabs

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"focus-lock/backend/clock"
)

// Sweeper reloads the foreground Chrome tab when it shows a blocked site. It
// does its UI Automation work on its own goroutine, so a slow or hung browser
// never delays the enforcement loop; checks that arrive while it is busy are
// dropped. Nothing (no goroutine, no COM) is set up until a session first
// blocks a site.
type Sweeper struct {
	log     func(string)
	once    sync.Once
	ch      chan []string
	started bool
	lastErr string
}

// NewSweeper returns a Sweeper that reports failures (once each) to log.
func NewSweeper(log func(string)) *Sweeper {
	return &Sweeper{log: log}
}

// Check is called on every fast enforcement tick with the blocked domains
// (browserpolicy.Patterns), or with nil when nothing is enforced. It never
// blocks. Call it from one goroutine.
func (s *Sweeper) Check(domains []string) {
	if len(domains) == 0 && !s.started {
		return
	}
	s.once.Do(func() {
		s.ch = make(chan []string, 1)
		s.started = true
		go s.run()
	})
	select {
	case s.ch <- domains:
	default:
	}
}

func (s *Sweeper) run() {
	// COM state belongs to the OS thread: keep this goroutine on one.
	runtime.LockOSThread()
	var (
		tr tracker
		ui *automation
	)
	for domains := range s.ch {
		now := clock.Default.Now()
		tr.setDomains(domains, now)
		hwnd := windows.GetForegroundWindow()
		if hwnd == 0 || !isChrome(hwnd) {
			continue
		}
		if !tr.needsLook(uintptr(hwnd), windowText(hwnd), now) {
			continue
		}
		if ui == nil {
			var err error
			if ui, err = newAutomation(); err != nil {
				s.report(fmt.Errorf("UI Automation unavailable: %w", err))
				ui = nil
				continue
			}
		}
		if err := s.sweep(ui, &tr, hwnd); err != nil {
			s.report(err)
		}
		tr.forget(isWindow)
	}
}

// sweep reads the window's address bar and reloads the tab if it shows a
// blocked site. A user typing in the address bar is left alone.
func (s *Sweeper) sweep(ui *automation, tr *tracker, hwnd windows.HWND) error {
	win, err := ui.elementFromHandle(hwnd)
	if err != nil {
		return err
	}
	defer release(win)
	omnibox, err := ui.findFirst(win, ui.omniboxCond)
	if err != nil || omnibox == nil {
		return err // no address bar: an app window or a page in full screen
	}
	defer release(omnibox)
	if focused, _ := boolProperty(omnibox, uiaHasKeyboardFocus); focused {
		return nil
	}
	address, err := stringProperty(omnibox, uiaValueValue)
	if err != nil || !tr.shouldReload(uintptr(hwnd), address) {
		return err
	}
	reload, err := ui.findFirst(win, ui.reloadCond)
	if err != nil || reload == nil {
		return errors.Join(err, errors.New("no Reload button found"))
	}
	defer release(reload)
	return invoke(reload)
}

func (s *Sweeper) report(err error) {
	if msg := "Open-tab check failed: " + err.Error(); msg != s.lastErr {
		s.lastErr = msg
		if s.log != nil {
			s.log(msg)
		}
	}
}

// --- Windows helpers -------------------------------------------------------

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	procGetWindowText = user32.NewProc("GetWindowTextW")
	procIsWindow      = user32.NewProc("IsWindow")

	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")

	oleaut32           = windows.NewLazySystemDLL("oleaut32.dll")
	procSysAllocString = oleaut32.NewProc("SysAllocString")
	procVariantClear   = oleaut32.NewProc("VariantClear")
)

// chromeWindowClass is the class of every Chromium top-level window; the exe
// name tells Chrome apart from Electron apps and other Chromium browsers.
const chromeWindowClass = "Chrome_WidgetWin_1"

func isChrome(hwnd windows.HWND) bool {
	buf := make([]uint16, 64)
	n, err := windows.GetClassName(hwnd, &buf[0], int32(len(buf)))
	if err != nil || windows.UTF16ToString(buf[:n]) != chromeWindowClass {
		return false
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	path := make([]uint16, windows.MAX_PATH)
	size := uint32(len(path))
	if err := windows.QueryFullProcessImageName(h, 0, &path[0], &size); err != nil {
		return false
	}
	return strings.EqualFold(filepath.Base(windows.UTF16ToString(path[:size])), "chrome.exe")
}

func windowText(hwnd windows.HWND) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowText.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func isWindow(hwnd uintptr) bool {
	r, _, _ := procIsWindow.Call(hwnd)
	return r != 0
}

// --- UI Automation (raw COM) ----------------------------------------------

// Vtable slots, from UIAutomationClient.h (IUnknown takes 0-2).
const (
	slotRelease                 = 2
	slotElementFromHandle       = 6  // IUIAutomation
	slotCreatePropertyCondition = 23 // IUIAutomation
	slotFindFirst               = 5  // IUIAutomationElement
	slotGetCurrentPropertyValue = 10 // IUIAutomationElement
	slotGetCurrentPatternAs     = 14 // IUIAutomationElement
	slotInvoke                  = 3  // IUIAutomationInvokePattern

	uiaClassName        = 30012
	uiaHasKeyboardFocus = 30008
	uiaValueValue       = 30045
	uiaInvokePattern    = 10000
	treeScopeDescendant = 4

	vtBool = 11
	vtBSTR = 8
)

var (
	clsidCUIAutomation = mustGUID("{FF48DBA4-60EF-4201-AA87-54103EEF594E}")
	iidIUIAutomation   = mustGUID("{30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}")
	iidInvokePattern   = mustGUID("{FB377FBE-8EA6-46D5-9C73-6499642D3059}")
)

func mustGUID(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

// variant is the 24-byte x64 VARIANT. val holds a BSTR or a VARIANT_BOOL.
type variant struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

type automation struct {
	auto, omniboxCond, reloadCond unsafe.Pointer
}

// Chrome's toolbar views expose their class names, which don't depend on the
// display language (the accessible names do).
const (
	omniboxClass = "OmniboxViewViews"
	reloadClass  = "ReloadButton"
)

func newAutomation() (*automation, error) {
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
		return nil, fmt.Errorf("CoInitializeEx: %w", err)
	}
	a := &automation{}
	r, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, windows.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&a.auto)))
	if err := hresult(r); err != nil {
		return nil, fmt.Errorf("CoCreateInstance: %w", err)
	}
	var err error
	if a.omniboxCond, err = a.classCondition(omniboxClass); err != nil {
		return nil, err
	}
	if a.reloadCond, err = a.classCondition(reloadClass); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *automation) classCondition(class string) (unsafe.Pointer, error) {
	name, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return nil, err
	}
	bstr, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(name)))
	if bstr == 0 {
		return nil, errors.New("SysAllocString failed")
	}
	v := variant{vt: vtBSTR, val: bstr}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	var cond unsafe.Pointer
	// x64 passes a VARIANT argument by reference.
	r := vcall(a.auto, slotCreatePropertyCondition, uiaClassName,
		uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&cond)))
	if err := hresult(r); err != nil {
		return nil, fmt.Errorf("CreatePropertyCondition: %w", err)
	}
	return cond, nil
}

func (a *automation) elementFromHandle(hwnd windows.HWND) (unsafe.Pointer, error) {
	var el unsafe.Pointer
	if err := hresult(vcall(a.auto, slotElementFromHandle, uintptr(hwnd), uintptr(unsafe.Pointer(&el)))); err != nil {
		return nil, fmt.Errorf("ElementFromHandle: %w", err)
	}
	return el, nil
}

// findFirst returns nil (and no error) when nothing matches.
func (a *automation) findFirst(el, cond unsafe.Pointer) (unsafe.Pointer, error) {
	var found unsafe.Pointer
	if err := hresult(vcall(el, slotFindFirst, treeScopeDescendant, uintptr(cond), uintptr(unsafe.Pointer(&found)))); err != nil {
		return nil, fmt.Errorf("FindFirst: %w", err)
	}
	return found, nil
}

func property(el unsafe.Pointer, id uintptr) (variant, error) {
	var v variant
	if err := hresult(vcall(el, slotGetCurrentPropertyValue, id, uintptr(unsafe.Pointer(&v)))); err != nil {
		return v, fmt.Errorf("GetCurrentPropertyValue: %w", err)
	}
	return v, nil
}

func stringProperty(el unsafe.Pointer, id uintptr) (string, error) {
	v, err := property(el, id)
	if err != nil {
		return "", err
	}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.vt != vtBSTR || v.val == 0 {
		return "", nil
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.val))), nil
}

func boolProperty(el unsafe.Pointer, id uintptr) (bool, error) {
	v, err := property(el, id)
	if err != nil {
		return false, err
	}
	return v.vt == vtBool && int16(v.val) != 0, nil
}

func invoke(el unsafe.Pointer) error {
	var pattern unsafe.Pointer
	if err := hresult(vcall(el, slotGetCurrentPatternAs, uiaInvokePattern,
		uintptr(unsafe.Pointer(&iidInvokePattern)), uintptr(unsafe.Pointer(&pattern)))); err != nil {
		return fmt.Errorf("GetCurrentPatternAs: %w", err)
	}
	if pattern == nil {
		return errors.New("the Reload button can't be pressed")
	}
	defer release(pattern)
	if err := hresult(vcall(pattern, slotInvoke)); err != nil {
		return fmt.Errorf("pressing Reload: %w", err)
	}
	return nil
}

func release(obj unsafe.Pointer) {
	if obj != nil {
		vcall(obj, slotRelease)
	}
}

// vcall calls method number slot of the COM object obj.
func vcall(obj unsafe.Pointer, slot uintptr, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, slot*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func hresult(r uintptr) error {
	if int32(r) < 0 {
		return syscall.Errno(r)
	}
	return nil
}
