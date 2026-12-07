package workload

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procSetThreadPriority    = kernel32.NewProc("SetThreadPriority")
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

func lowerThreadPriority() {
	const belowNormal = -1 // THREAD_PRIORITY_BELOW_NORMAL
	prio := int32(belowNormal)
	thread, _, _ := procGetCurrentThread.Call()
	_, _, _ = procSetThreadPriority.Call(thread, uintptr(prio))
}
