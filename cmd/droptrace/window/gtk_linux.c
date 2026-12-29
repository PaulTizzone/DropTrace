//go:build linux && cgo && (gui || viewergui)

// The GTK side of the dashboard window and its dialogs, shared by the Linux
// desktop app (-tags gui, with the tray in tray_linux.c) and the Viewer's own
// window (-tags viewergui): see gtk_linux.go.

#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include "gui_linux.h"


static GtkWidget *dt_win = NULL;
static WebKitWebView *dt_view = NULL;
static int dt_ephemeral = 0; // keep nothing on disk (the Viewer)

// ---- running Go code on the GTK thread ----

static gboolean dt_idle_cb(gpointer data) {
	goMainQueue();
	return G_SOURCE_REMOVE;
}
void dt_wake(void) { g_idle_add(dt_idle_cb, NULL); }

// ---- the dashboard window ----

static void dt_on_message(WebKitUserContentManager *m, WebKitJavascriptResult *r, gpointer data) {
	JSCValue *v = webkit_javascript_result_get_js_value(r);
	char *s = jsc_value_to_string(v);
	goBridgeMessage(s);
	g_free(s);
}

static gboolean dt_on_delete(GtkWidget *w, GdkEvent *e, gpointer data) {
	gtk_widget_hide(w); // kept for next time; the tray stays
	goWindowClosed();
	return TRUE;
}

// Links and downloads are handled by the page (bridge.js); anything that
// still tries to leave the page is stopped here.
// The window only ever shows the app's own page (loaded from a string, at
// about:blank). Any navigation elsewhere, or a new window, is refused, since
// the page can talk to the program; web links open in the usual browser.
static gboolean dt_on_policy(WebKitWebView *v, WebKitPolicyDecision *d, WebKitPolicyDecisionType t, gpointer data) {
	if (t != WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION && t != WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
		return FALSE;
	}
	WebKitNavigationAction *a = webkit_navigation_policy_decision_get_navigation_action(WEBKIT_NAVIGATION_POLICY_DECISION(d));
	const char *uri = webkit_uri_request_get_uri(webkit_navigation_action_get_request(a));
	if (t == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION && uri != NULL && g_str_has_prefix(uri, "about:")) {
		return FALSE; // the app's own page (and its #tab links)
	}
	if (uri != NULL && (g_str_has_prefix(uri, "https://") || g_str_has_prefix(uri, "http://")) && webkit_navigation_action_is_user_gesture(a)) {
		g_app_info_launch_default_for_uri(uri, NULL, NULL);
	}
	webkit_policy_decision_ignore(d);
	return TRUE;
}

// The window opens no bigger than the screen has room for, or a panel hides
// the bottom of the page (#142). The rest of the height is for the title bar
// and the panel: Wayland doesn't say how much of the screen a panel takes.
static void dt_fit_screen(int *width, int *height) {
	GdkDisplay *d = gdk_display_get_default();
	GdkMonitor *m = d != NULL ? gdk_display_get_primary_monitor(d) : NULL;
	if (m == NULL && d != NULL) m = gdk_display_get_monitor(d, 0);
	if (m == NULL) return;
	GdkRectangle a;
	gdk_monitor_get_workarea(m, &a);
	if (a.width <= 0 || a.height <= 0) return;
	*width = MIN(*width, a.width);
	*height = MIN(*height, a.height * 88 / 100);
}

void dt_show_window(const char *html, int width, int height, const char *icon) {
	if (dt_win != NULL) {
		gtk_window_present(GTK_WINDOW(dt_win));
		return;
	}
	dt_win = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_title(GTK_WINDOW(dt_win), "DropTrace");
	dt_fit_screen(&width, &height);
	gtk_window_set_default_size(GTK_WINDOW(dt_win), width, height);
	gtk_window_set_position(GTK_WINDOW(dt_win), GTK_WIN_POS_CENTER);
	if (icon != NULL) gtk_window_set_icon_from_file(GTK_WINDOW(dt_win), icon, NULL);
	g_signal_connect(dt_win, "delete-event", G_CALLBACK(dt_on_delete), NULL);

	WebKitUserContentManager *ucm = webkit_user_content_manager_new();
	g_signal_connect(ucm, "script-message-received::dt", G_CALLBACK(dt_on_message), NULL);
	webkit_user_content_manager_register_script_message_handler(ucm, "dt");
	if (dt_ephemeral) {
		// The Viewer's web context is ephemeral: its storage, cache and
		// the rest stay in memory, so it leaves nothing behind, as on Windows
		// (the default context would make folders in ~/.cache and ~/.local/share).
		WebKitWebContext *ctx = webkit_web_context_new_ephemeral();
		dt_view = WEBKIT_WEB_VIEW(g_object_new(WEBKIT_TYPE_WEB_VIEW, "web-context", ctx, "user-content-manager", ucm, NULL));
		g_object_unref(ctx); // the view holds it
	} else {
		dt_view = WEBKIT_WEB_VIEW(webkit_web_view_new_with_user_content_manager(ucm));
	}
	g_signal_connect(dt_view, "decide-policy", G_CALLBACK(dt_on_policy), NULL);
	WebKitSettings *st = webkit_web_view_get_settings(dt_view);
	webkit_settings_set_enable_developer_extras(st, getenv("DT_DEVTOOLS") != NULL);
	gtk_container_add(GTK_CONTAINER(dt_win), GTK_WIDGET(dt_view));
	webkit_web_view_load_html(dt_view, html, "about:blank");
	gtk_widget_show_all(dt_win);
	gtk_window_present(GTK_WINDOW(dt_win));
}

void dt_run_js(const char *js) {
	if (dt_view != NULL) webkit_web_view_run_javascript(dt_view, js, NULL, NULL, NULL);
}

int dt_window_visible(void) { return dt_win != NULL && gtk_widget_get_visible(dt_win); }

void dt_set_ephemeral(int on) { dt_ephemeral = on; }

void dt_set_title(const char *title) {
	if (dt_win != NULL) gtk_window_set_title(GTK_WINDOW(dt_win), title);
}

// ---- dialogs ----

// mode 0: Save As (suggested is the file name); mode 1: choose a folder.
char *dt_file_dialog(int mode, const char *title, const char *suggested) {
	GtkFileChooserAction act = mode == 1 ? GTK_FILE_CHOOSER_ACTION_SELECT_FOLDER : GTK_FILE_CHOOSER_ACTION_SAVE;
	GtkFileChooserNative *d = gtk_file_chooser_native_new(title, dt_win ? GTK_WINDOW(dt_win) : NULL, act,
		mode == 1 ? "_Choose" : "_Save", "_Cancel");
	GtkFileChooser *fc = GTK_FILE_CHOOSER(d);
	if (mode == 0) {
		gtk_file_chooser_set_do_overwrite_confirmation(fc, TRUE);
		gtk_file_chooser_set_current_name(fc, suggested);
		const char *docs = g_get_user_special_dir(G_USER_DIRECTORY_DOCUMENTS);
		if (docs != NULL) gtk_file_chooser_set_current_folder(fc, docs);
	}
	char *out = NULL;
	if (gtk_native_dialog_run(GTK_NATIVE_DIALOG(d)) == GTK_RESPONSE_ACCEPT) {
		char *f = gtk_file_chooser_get_filename(fc);
		if (f != NULL) {
			out = strdup(f);
			g_free(f);
		}
	}
	g_object_unref(d);
	return out;
}

// The Open box for one file: kind names the patterns (space-separated, like
// "*.zip *.tar.gz"), and "All files" follows. It starts in Downloads. In a
// Flatpak it's the desktop's own, through the file chooser portal.
char *dt_open_dialog(const char *title, const char *kind, const char *patterns) {
	GtkFileChooserNative *d = gtk_file_chooser_native_new(title, dt_win ? GTK_WINDOW(dt_win) : NULL,
		GTK_FILE_CHOOSER_ACTION_OPEN, "_Open", "_Cancel");
	GtkFileChooser *fc = GTK_FILE_CHOOSER(d);
	GtkFileFilter *f = gtk_file_filter_new();
	gtk_file_filter_set_name(f, kind);
	char **pats = g_strsplit(patterns, " ", -1);
	for (char **p = pats; *p != NULL; p++) {
		if (**p != '\0') gtk_file_filter_add_pattern(f, *p);
	}
	g_strfreev(pats);
	gtk_file_chooser_add_filter(fc, f);
	GtkFileFilter *all = gtk_file_filter_new();
	gtk_file_filter_set_name(all, "All files");
	gtk_file_filter_add_pattern(all, "*");
	gtk_file_chooser_add_filter(fc, all);
	const char *dl = g_get_user_special_dir(G_USER_DIRECTORY_DOWNLOAD);
	if (dl != NULL && g_file_test(dl, G_FILE_TEST_IS_DIR)) gtk_file_chooser_set_current_folder(fc, dl);
	char *out = NULL;
	if (gtk_native_dialog_run(GTK_NATIVE_DIALOG(d)) == GTK_RESPONSE_ACCEPT) {
		char *file = gtk_file_chooser_get_filename(fc);
		if (file != NULL) {
			out = strdup(file);
			g_free(file);
		}
	}
	g_object_unref(d);
	return out;
}

void dt_message(const char *text) {
	GtkWidget *d = gtk_message_dialog_new(dt_win ? GTK_WINDOW(dt_win) : NULL, GTK_DIALOG_MODAL, GTK_MESSAGE_INFO, GTK_BUTTONS_OK, "%s", text);
	gtk_window_set_title(GTK_WINDOW(d), "DropTrace");
	gtk_dialog_run(GTK_DIALOG(d));
	gtk_widget_destroy(d);
}

// dt_confirm asks a yes/no question; 1 for Yes.
int dt_confirm(const char *text) {
	GtkWidget *d = gtk_message_dialog_new(dt_win ? GTK_WINDOW(dt_win) : NULL, GTK_DIALOG_MODAL, GTK_MESSAGE_QUESTION, GTK_BUTTONS_YES_NO, "%s", text);
	gtk_window_set_title(GTK_WINDOW(d), "DropTrace");
	int r = gtk_dialog_run(GTK_DIALOG(d));
	gtk_widget_destroy(d);
	return r == GTK_RESPONSE_YES;
}

// dt_set_app_id names the program after its app ID (io.github.paultizzone.DropTrace,
// or the Viewer's io.github.paultizzone.DropTrace.Viewer),
// so desktops match its windows to the .desktop file and icon. Call before gtk_init.
void dt_set_app_id(const char *id) {
    g_set_prgname(id);
}
