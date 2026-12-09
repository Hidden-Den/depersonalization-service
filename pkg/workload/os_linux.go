package workload

import "syscall"

func physicalMemory() int64 {
	var info syscall.Sysinfo_t
	if err := syscall.Sysinfo(&info); err != nil {
		return 0
	}
	return int64(info.Totalram) * int64(info.Unit)
}

// lowerThreadPriority raises the niceness of the current thread only. The returned function
// tries to put the previous niceness back; without CAP_SYS_NICE Linux refuses that, and
// it reports false.
func lowerThreadPriority() (restore func() bool) {
	tid := syscall.Gettid()
	raw, err := syscall.Getpriority(syscall.PRIO_PROCESS, tid)
	if err != nil {
		return func() bool { return false }
	}
	prev := 20 - raw // the raw syscall returns 20 - nice
	if prev >= 10 {
		return func() bool { return true }
	}
	if syscall.Setpriority(syscall.PRIO_PROCESS, tid, 10) != nil {
		return func() bool { return true }
	}
	return func() bool { return syscall.Setpriority(syscall.PRIO_PROCESS, tid, prev) == nil }
}
