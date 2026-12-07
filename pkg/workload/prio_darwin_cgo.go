//go:build darwin && cgo

package workload

/*
#include <pthread/qos.h>

static void dep_lower_qos(void) { pthread_set_qos_class_self_np(QOS_CLASS_UTILITY, 0); }
*/
import "C"

func lowerThreadPriority() { C.dep_lower_qos() }
