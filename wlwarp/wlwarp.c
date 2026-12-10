//go:build linux && !android

#include <stdlib.h>
#include <string.h>
#include <wayland-client.h>
#include "pointer_warp.h"
#include "wlwarp.h"

// All the objects created here live on a private event queue, so that the
// toolkit dispatching the default queue (gio) never sees their events.

static void seat_capabilities(void *data, struct wl_seat *seat, uint32_t caps);
static void seat_name(void *data, struct wl_seat *seat, const char *name) {}

static const struct wl_seat_listener seat_listener = {
	.capabilities = seat_capabilities,
	.name = seat_name,
};

static void pointer_enter(void *data, struct wl_pointer *p, uint32_t serial, struct wl_surface *surf, wl_fixed_t x, wl_fixed_t y) {
	struct wlwarp *w = data;
	w->focus = surf;
	w->enter_serial = serial;
}

static void pointer_leave(void *data, struct wl_pointer *p, uint32_t serial, struct wl_surface *surf) {
	struct wlwarp *w = data;
	if (w->focus == surf) {
		w->focus = NULL;
	}
}

static void pointer_motion(void *data, struct wl_pointer *p, uint32_t time, wl_fixed_t x, wl_fixed_t y) {}
static void pointer_button(void *data, struct wl_pointer *p, uint32_t serial, uint32_t time, uint32_t button, uint32_t state) {}
static void pointer_axis(void *data, struct wl_pointer *p, uint32_t time, uint32_t axis, wl_fixed_t value) {}

// The seat is bound at version 1, so only version 1 pointer events are ever sent.
static const struct wl_pointer_listener pointer_listener = {
	.enter = pointer_enter,
	.leave = pointer_leave,
	.motion = pointer_motion,
	.button = pointer_button,
	.axis = pointer_axis,
};

static void seat_capabilities(void *data, struct wl_seat *seat, uint32_t caps) {
	struct wlwarp *w = data;
	int has = (caps & WL_SEAT_CAPABILITY_POINTER) != 0;
	if (has && w->pointer == NULL) {
		w->pointer = wl_seat_get_pointer(seat);
		wl_pointer_add_listener(w->pointer, &pointer_listener, w);
	} else if (!has && w->pointer != NULL) {
		wl_pointer_destroy(w->pointer);
		w->pointer = NULL;
		w->focus = NULL;
	}
}

static void registry_global(void *data, struct wl_registry *reg, uint32_t name, const char *iface, uint32_t version) {
	struct wlwarp *w = data;
	if (strcmp(iface, wl_seat_interface.name) == 0 && w->seat == NULL) {
		w->seat = wl_registry_bind(reg, name, &wl_seat_interface, 1);
		wl_seat_add_listener(w->seat, &seat_listener, w);
	} else if (strcmp(iface, wp_pointer_warp_v1_interface.name) == 0 && w->warp == NULL) {
		w->warp = wl_registry_bind(reg, name, &wp_pointer_warp_v1_interface, 1);
	}
}

static void registry_global_remove(void *data, struct wl_registry *reg, uint32_t name) {}

static const struct wl_registry_listener registry_listener = {
	.global = registry_global,
	.global_remove = registry_global_remove,
};

struct wlwarp *wlwarp_new(struct wl_display *dpy) {
	struct wlwarp *w = calloc(1, sizeof(struct wlwarp));
	if (w == NULL) {
		return NULL;
	}
	w->dpy = dpy;
	w->queue = wl_display_create_queue(dpy);
	if (w->queue == NULL) {
		free(w);
		return NULL;
	}
	struct wl_display *wrapper = wl_proxy_create_wrapper(dpy);
	if (wrapper == NULL) {
		wl_event_queue_destroy(w->queue);
		free(w);
		return NULL;
	}
	wl_proxy_set_queue((struct wl_proxy *)wrapper, w->queue);
	w->reg = wl_display_get_registry(wrapper);
	wl_proxy_wrapper_destroy(wrapper);
	wl_registry_add_listener(w->reg, &registry_listener, w);

	// First roundtrip receives the globals, the second the seat capabilities
	// and, if the pointer is already inside a surface, its enter event.
	wl_display_roundtrip_queue(dpy, w->queue);
	wl_display_roundtrip_queue(dpy, w->queue);

	return w;
}

int wlwarp_available(struct wlwarp *w) {
	return w->warp != NULL;
}

int wlwarp_warp(struct wlwarp *w, struct wl_surface *surf, int x, int y) {
	// Process the events that gio's reader thread already queued for us.
	if (wl_display_dispatch_queue_pending(w->dpy, w->queue) < 0) {
		return -1;
	}
	if (w->warp == NULL || w->pointer == NULL || w->focus != surf) {
		return 0;
	}
	wp_pointer_warp_v1_warp_pointer(w->warp, surf, w->pointer, wl_fixed_from_int(x), wl_fixed_from_int(y), w->enter_serial);
	wl_display_flush(w->dpy);
	return 1;
}
