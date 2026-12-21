//go:build linux

// Package wlqueue lets packages talk to Wayland protocols the toolkit (gio)
// does not know about, sharing the toolkit's display connection.
//
// A Queue owns a private event queue and a registry bound to it: gio reads
// events for our objects from the socket but only dispatches its default
// queue, so they wait in the private queue until we dispatch them, and gio
// never sees them.
//
// Objects returned by Bind, and every object created through them, belong to
// the private queue. Bind is called outside of dispatch, so the caller can
// add listeners to the returned object before any of its events is
// dispatched. Pass the object to C code to do that.
//
// A Queue can be shared by several packages. Dispatching it runs the
// listeners of every object on it, so everything touching the queue or its
// objects (Bind, Roundtrip, DispatchPending, requests on the objects and
// reads of state written by their listeners) must be done holding its lock.
package wlqueue

/*
#cgo pkg-config: wayland-client
#include <stdlib.h>
#include "wlqueue.h"
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

type Queue struct {
	mu sync.Mutex
	q  *C.struct_wlqueue
}

// New creates a private event queue on display, a *wl_display, and does a
// roundtrip to collect the advertised globals. Returns nil on failure.
// Note that the roundtrip reads events from the connection, gio may need to
// be woken up afterwards to process the events it queued.
func New(display unsafe.Pointer) *Queue {
	if display == nil {
		return nil
	}
	q := C.wlqueue_new((*C.struct_wl_display)(display))
	if q == nil {
		return nil
	}
	return &Queue{q: q}
}

// Lock locks the queue.
func (q *Queue) Lock() { q.mu.Lock() }

// Unlock unlocks the queue.
func (q *Queue) Unlock() { q.mu.Unlock() }

// Bind binds the first advertised global implementing iface, a
// *wl_interface, at the given version or the highest one the compositor
// supports if it is lower. Returns the new proxy, or nil if the global is not
// advertised.
func (q *Queue) Bind(iface unsafe.Pointer, version uint32) unsafe.Pointer {
	if q == nil {
		return nil
	}
	return C.wlqueue_bind(q.q, (*C.struct_wl_interface)(iface), C.uint32_t(version))
}

// Display returns the display, a *wl_display.
func (q *Queue) Display() unsafe.Pointer {
	return unsafe.Pointer(q.q.dpy)
}

// Roundtrip blocks until the compositor has processed all requests sent so
// far, dispatching the private queue in the meantime.
func (q *Queue) Roundtrip() error {
	if C.wl_display_roundtrip_queue(q.q.dpy, q.q.queue) < 0 {
		return errDisplay
	}
	return nil
}

// DispatchPending dispatches the events already read into the private queue,
// without blocking.
func (q *Queue) DispatchPending() error {
	if C.wl_display_dispatch_queue_pending(q.q.dpy, q.q.queue) < 0 {
		return errDisplay
	}
	return nil
}

var errDisplay = errors.New("wayland display error")
