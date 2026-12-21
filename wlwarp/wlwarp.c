//go:build linux && !android

#include <stdlib.h>
#include <wayland-client.h>
#include "pointer_warp.h"
#include "wlwarp.h"

// All the objects used here live on a private event queue (see package
// wlqueue), the Go side dispatches it.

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

struct wlwarp *wlwarp_new(struct wl_display *dpy, struct wl_seat *seat, struct wp_pointer_warp_v1 *warp) {
	struct wlwarp *w = calloc(1, sizeof(struct wlwarp));
	if (w == NULL) {
		return NULL;
	}
	w->dpy = dpy;
	w->seat = seat;
	w->warp = warp;
	if (seat != NULL) {
		wl_seat_add_listener(seat, &seat_listener, w);
	}
	return w;
}

int wlwarp_available(struct wlwarp *w) {
	return w->warp != NULL;
}

int wlwarp_warp(struct wlwarp *w, struct wl_surface *surf, int x, int y) {
	if (w->warp == NULL || w->pointer == NULL || w->focus != surf) {
		return 0;
	}
	wp_pointer_warp_v1_warp_pointer(w->warp, surf, w->pointer, wl_fixed_from_int(x), wl_fixed_from_int(y), w->enter_serial);
	wl_display_flush(w->dpy);
	return 1;
}
