//go:build darwin && !cgo

package workload

func lowerThreadPriority() (restore func() bool) { return func() bool { return true } }
