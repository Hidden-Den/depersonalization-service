package workload

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procSetThreadPriority    = kernel32.NewProc("SetThreadPriority")
	procGetThreadPriority    = kernel32.NewProc("GetThreadPriority")
	procGetCurrentThread     = kernel32.NewProc("GetCurrentThread")
)

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

func physicalMemory() int64 {
	st := memoryStatusEx{}
	st.length = uint32(unsafe.Sizeof(st))
	if ok, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st))); ok == 0 {
		return 0
	}
	return int64(st.totalPhys)
}

// lowerThreadPriority sets the current thread to below-normal priority. The returned
// function puts the previous priority back and reports whether it succeeded.
func lowerThreadPriority() (restore func() bool) {
	const (
		belowNormal   = -1         // THREAD_PRIORITY_BELOW_NORMAL
		errorPriority = 0x7fffffff // THREAD_PRIORITY_ERROR_RETURN
	)
	thread, _, _ := procGetCurrentThread.Call()
	r, _, _ := procGetThreadPriority.Call(thread)
	prev := int32(r)
	if prev == errorPriority {
		return func() bool { return false }
	}
	low := int32(belowNormal)
	if ok, _, _ := procSetThreadPriority.Call(thread, uintptr(low)); ok == 0 {
		return func() bool { return true }
	}
	return func() bool {
		ok, _, _ := procSetThreadPriority.Call(thread, uintptr(prev))
		return ok != 0
	}
}
