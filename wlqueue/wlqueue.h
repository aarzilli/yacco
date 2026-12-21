#ifndef YACCO_WLQUEUE_H
#define YACCO_WLQUEUE_H

#include <stdint.h>
#include <wayland-client.h>

struct wlqueue_global {
	uint32_t name;
	char *iface;
	uint32_t version;
};

struct wlqueue {
	struct wl_display *dpy;
	struct wl_event_queue *queue;
	struct wl_registry *reg;
	struct wlqueue_global *globals;
	int nglobals, capglobals;
};

struct wlqueue *wlqueue_new(struct wl_display *dpy);
int wlqueue_poll(struct wl_display *dpy);
void *wlqueue_bind(struct wlqueue *q, const struct wl_interface *iface, uint32_t version);

#endif
