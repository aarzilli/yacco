#define _GNU_SOURCE

#include <string.h>
#include <sys/mman.h>
#include <unistd.h>
#include <wayland-client.h>

#include "wlicon.h"
#include "xdg-toplevel-icon-v1-client-protocol.h"

#define MAX_SIZES 16
#define MAX_TOPLEVELS 16

struct icon_ctx {
	struct wl_display *dpy;
	struct wl_shm *shm;
	struct xdg_toplevel_icon_manager_v1 *mgr;
	int32_t sizes[MAX_SIZES];
	int nsizes;
	// done is set by the done event: the compositor can send the list of
	// sizes again, the next icon_size event starts a new list.
	int done;
};

// Icon currently set on a toplevel. Both the icon object and its buffer must
// be kept alive until the icon is replaced.
struct icon_state {
	struct xdg_toplevel *toplevel;
	struct xdg_toplevel_icon_v1 *icon;
	struct wl_buffer *buf;
};

// There is only ever one display per process, the objects bound to it are
// set up once by nucular_wl_icon_init.
static struct icon_ctx ctx;
static struct icon_state state[MAX_TOPLEVELS];

static void manager_icon_size(void *data, struct xdg_toplevel_icon_manager_v1 *mgr, int32_t size) {
	struct icon_ctx *c = data;
	if (c->done) {
		c->done = 0;
		c->nsizes = 0;
	}
	if (c->nsizes < MAX_SIZES) {
		c->sizes[c->nsizes++] = size;
	}
}

static void manager_done(void *data, struct xdg_toplevel_icon_manager_v1 *mgr) {
	struct icon_ctx *c = data;
	c->done = 1;
}

static const struct xdg_toplevel_icon_manager_v1_listener manager_listener = {
	manager_icon_size,
	manager_done,
};

void nucular_wl_icon_init(struct wl_display *dpy, struct wl_shm *shm, struct xdg_toplevel_icon_manager_v1 *mgr) {
	memset(&ctx, 0, sizeof(ctx));
	ctx.dpy = dpy;
	ctx.shm = shm;
	ctx.mgr = mgr;
	// the icon_size events are sent as soon as the manager is bound, the Go
	// side receives them with a roundtrip
	xdg_toplevel_icon_manager_v1_add_listener(ctx.mgr, &manager_listener, &ctx);
}

// setstate destroys the icon previously set on toplevel and remembers the new
// one. If there is no room left to remember it the old icon is leaked instead,
// destroying it would reset the icon of its toplevel.
static void setstate(struct xdg_toplevel *toplevel, struct xdg_toplevel_icon_v1 *icon, struct wl_buffer *buf) {
	struct icon_state *slot = NULL;
	for (int i = 0; i < MAX_TOPLEVELS; i++) {
		if (state[i].toplevel == toplevel) {
			// the buffer must outlive the icon it is attached to
			xdg_toplevel_icon_v1_destroy(state[i].icon);
			wl_buffer_destroy(state[i].buf);
			slot = &state[i];
			break;
		}
		if (state[i].toplevel == NULL && slot == NULL) {
			slot = &state[i];
		}
	}
	if (slot == NULL) {
		return;
	}
	slot->toplevel = toplevel;
	slot->icon = icon;
	slot->buf = buf;
}

int nucular_wl_icon_sizes(int32_t *sizes, int max) {
	struct icon_ctx *c = &ctx;
	int n = c->nsizes < max ? c->nsizes : max;
	memcpy(sizes, c->sizes, n * sizeof(int32_t));
	return n;
}

int nucular_wl_icon_set(struct xdg_toplevel *toplevel, struct wl_surface *surface, int32_t size, const void *pixels) {
	struct icon_ctx *c = &ctx;

	int32_t stride = size * 4;
	size_t nbytes = (size_t)stride * (size_t)size;

	int fd = memfd_create("nucular-icon", MFD_CLOEXEC);
	if (fd < 0) {
		return -1;
	}
	if (ftruncate(fd, nbytes) < 0) {
		close(fd);
		return -1;
	}
	void *p = mmap(NULL, nbytes, PROT_READ|PROT_WRITE, MAP_SHARED, fd, 0);
	if (p == MAP_FAILED) {
		close(fd);
		return -1;
	}
	memcpy(p, pixels, nbytes);
	munmap(p, nbytes);

	struct wl_shm_pool *pool = wl_shm_create_pool(c->shm, fd, nbytes);
	close(fd);
	if (pool == NULL) {
		return -1;
	}
	struct wl_buffer *buf = wl_shm_pool_create_buffer(pool, 0, size, size, stride, WL_SHM_FORMAT_ARGB8888);
	wl_shm_pool_destroy(pool);
	if (buf == NULL) {
		return -1;
	}

	struct xdg_toplevel_icon_v1 *icon = xdg_toplevel_icon_manager_v1_create_icon(c->mgr);
	if (icon == NULL) {
		wl_buffer_destroy(buf);
		return -1;
	}
	xdg_toplevel_icon_v1_add_buffer(icon, buf, 1);
	xdg_toplevel_icon_manager_v1_set_icon(c->mgr, toplevel, icon);

	// setting the icon is double buffered, it is applied by the next commit
	wl_surface_commit(surface);
	wl_display_flush(c->dpy);

	setstate(toplevel, icon, buf);

	return 0;
}
