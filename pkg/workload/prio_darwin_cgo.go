//go:build darwin && cgo

package workload

/*
#include <pthread.h>
#include <pthread/qos.h>

static int dep_get_qos(qos_class_t *cls, int *rel) {
	return pthread_get_qos_class_np(pthread_self(), cls, rel);
}
static int dep_set_qos(qos_class_t cls, int rel) { return pthread_set_qos_class_self_np(cls, rel); }
*/
import "C"

// lowerThreadPriority moves the current thread to the utility QoS class. The returned
// function puts the previous class back, or the default class if the system refuses it.
//
// It always reports success: on macOS the thread must go back to the runtime's pool, since
// destroying it can crash the app (see goLow). A thread left at a lower QoS is the lesser harm.
func lowerThreadPriority() (restore func() bool) {
	var cls C.qos_class_t
	var rel C.int
	if C.dep_get_qos(&cls, &rel) != 0 {
		cls, rel = C.QOS_CLASS_DEFAULT, 0
	}
	if C.dep_set_qos(C.QOS_CLASS_UTILITY, 0) != 0 {
		return func() bool { return true }
	}
	return func() bool {
		if C.dep_set_qos(cls, rel) != 0 {
			C.dep_set_qos(C.QOS_CLASS_DEFAULT, 0)
		}
		return true
	}
}
