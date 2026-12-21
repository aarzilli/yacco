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
//
// Events are dispatched only when someone calls Roundtrip or DispatchPending,
// unless StartDispatcher has been called.
package wlqueue

/*
#cgo pkg-config: wayland-client
#include <stdlib.h>
#include "wlqueue.h"
*/
import "C"

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"
)

type Queue struct {
	mu             sync.Mutex
	q              *C.struct_wlqueue
	dispatcherOnce sync.Once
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

// StartDispatcher starts a goroutine that dispatches events as soon as they
// arrive, for the protocols that need it. Calling it again does nothing.
//
// The goroutine reads from the connection concurrently with gio, which is
// supported by libwayland as long as every reader uses the
// wl_display_prepare_read protocol, as gio does.
func (q *Queue) StartDispatcher() {
	q.dispatcherOnce.Do(func() {
		go q.dispatchLoop()
	})
}

func (q *Queue) dispatchLoop() {
	runtime.LockOSThread()
	dpy, queue := q.q.dpy, q.q.queue
	for {
		q.Lock()
		for C.wl_display_prepare_read_queue(dpy, queue) != 0 {
			if C.wl_display_dispatch_queue_pending(dpy, queue) < 0 {
				q.Unlock()
				return
			}
		}
		q.Unlock()

		// Errors (EAGAIN included) are ignored: the requests are sent by
		// the next flush and a broken connection is noticed by poll.
		C.wl_display_flush(dpy)

		switch C.wlqueue_poll(dpy) {
		case 1:
			if C.wl_display_read_events(dpy) < 0 {
				return
			}
		case 0:
			C.wl_display_cancel_read(dpy)
			continue
		default:
			C.wl_display_cancel_read(dpy)
			return
		}

		q.Lock()
		ret := C.wl_display_dispatch_queue_pending(dpy, queue)
		q.Unlock()
		if ret < 0 {
			return
		}
	}
}
