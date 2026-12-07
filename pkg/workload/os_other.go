//go:build !linux && !windows && !darwin

package workload

func physicalMemory() int64 { return 0 }

func lowerThreadPriority() {}
