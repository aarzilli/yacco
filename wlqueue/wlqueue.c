//go:build linux

#include <errno.h>
#include <poll.h>
#include <stdlib.h>
#include <string.h>
#include <wayland-client.h>
#include "wlqueue.h"

static void registry_global(void *data, struct wl_registry *reg, uint32_t name, const char *iface, uint32_t version) {
	struct wlqueue *q = data;
	if (q->nglobals == q->capglobals) {
		int cap = q->capglobals ? q->capglobals * 2 : 32;
		struct wlqueue_global *g = realloc(q->globals, cap * sizeof(struct wlqueue_global));
		if (g == NULL) {
			return;
		}
		q->globals = g;
		q->capglobals = cap;
	}
	char *s = strdup(iface);
	if (s == NULL) {
		return;
	}
	q->globals[q->nglobals++] = (struct wlqueue_global){ .name = name, .iface = s, .version = version };
}

static void registry_global_remove(void *data, struct wl_registry *reg, uint32_t name) {
	struct wlqueue *q = data;
	for (int i = 0; i < q->nglobals; i++) {
		if (q->globals[i].name == name) {
			free(q->globals[i].iface);
			q->globals[i] = q->globals[--q->nglobals];
			return;
		}
	}
}

static const struct wl_registry_listener registry_listener = {
	.global = registry_global,
	.global_remove = registry_global_remove,
};

struct wlqueue *wlqueue_new(struct wl_display *dpy) {
	struct wlqueue *q = calloc(1, sizeof(struct wlqueue));
	if (q == NULL) {
		return NULL;
	}
	q->dpy = dpy;
	q->queue = wl_display_create_queue(dpy);
	if (q->queue == NULL) {
		free(q);
		return NULL;
	}
	struct wl_display *wrapper = wl_proxy_create_wrapper(dpy);
	if (wrapper == NULL) {
		wl_event_queue_destroy(q->queue);
		free(q);
		return NULL;
	}
	wl_proxy_set_queue((struct wl_proxy *)wrapper, q->queue);
	q->reg = wl_display_get_registry(wrapper);
	wl_proxy_wrapper_destroy(wrapper);
	if (q->reg == NULL) {
		wl_event_queue_destroy(q->queue);
		free(q);
		return NULL;
	}
	// Everything created through reg inherits its event queue.
	wl_registry_add_listener(q->reg, &registry_listener, q);
	wl_display_roundtrip_queue(dpy, q->queue);
	return q;
}

void *wlqueue_bind(struct wlqueue *q, const struct wl_interface *iface, uint32_t version) {
	for (int i = 0; i < q->nglobals; i++) {
		struct wlqueue_global *g = &q->globals[i];
		if (strcmp(g->iface, iface->name) != 0) {
			continue;
		}
		if (version > g->version) {
			version = g->version;
		}
		return wl_registry_bind(q->reg, g->name, iface, version);
	}
	return NULL;
}

// wlqueue_poll waits for the display connection to become readable. Returns 1
// if it is, 0 if interrupted, -1 on error.
int wlqueue_poll(struct wl_display *dpy) {
	struct pollfd pfd = { .fd = wl_display_get_fd(dpy), .events = POLLIN };
	if (poll(&pfd, 1, -1) < 0) {
		return errno == EINTR ? 0 : -1;
	}
	if (pfd.revents & (POLLERR | POLLHUP | POLLNVAL)) {
		return -1;
	}
	return (pfd.revents & POLLIN) ? 1 : 0;
}
