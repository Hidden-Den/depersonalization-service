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
// function puts the previous class back and reports whether it succeeded.
func lowerThreadPriority() (restore func() bool) {
	var cls C.qos_class_t
	var rel C.int
	if C.dep_get_qos(&cls, &rel) != 0 {
		return func() bool { return false }
	}
	if C.dep_set_qos(C.QOS_CLASS_UTILITY, 0) != 0 {
		return func() bool { return true }
	}
	return func() bool { return C.dep_set_qos(cls, rel) == 0 }
}
