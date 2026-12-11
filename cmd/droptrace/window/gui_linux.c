//go:build linux && gui && cgo

// The GTK side of the Linux desktop app: see gui_linux.go. Only built with
// -tags gui (and cgo) on Linux.

#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>
#include <libayatana-appindicator/app-indicator.h>
#include "gui_linux.h"


static GtkWidget *dt_win = NULL;
static WebKitWebView *dt_view = NULL;
static AppIndicator *dt_ind = NULL;
static GtkWidget *dt_items[16];
static GtkWidget *dt_prof_menu = NULL; // the Profiles submenu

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

void dt_show_window(const char *html, int width, int height, const char *icon) {
	if (dt_win != NULL) {
		gtk_window_present(GTK_WINDOW(dt_win));
		return;
	}
	dt_win = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_title(GTK_WINDOW(dt_win), "DropTrace");
	gtk_window_set_default_size(GTK_WINDOW(dt_win), width, height);
	gtk_window_set_position(GTK_WINDOW(dt_win), GTK_WIN_POS_CENTER);
	if (icon != NULL) gtk_window_set_icon_from_file(GTK_WINDOW(dt_win), icon, NULL);
	g_signal_connect(dt_win, "delete-event", G_CALLBACK(dt_on_delete), NULL);

	WebKitUserContentManager *ucm = webkit_user_content_manager_new();
	g_signal_connect(ucm, "script-message-received::dt", G_CALLBACK(dt_on_message), NULL);
	webkit_user_content_manager_register_script_message_handler(ucm, "dt");
	dt_view = WEBKIT_WEB_VIEW(webkit_web_view_new_with_user_content_manager(ucm));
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

// ---- the tray icon ----

static void dt_on_menu(GtkMenuItem *item, gpointer id) { goMenu(GPOINTER_TO_INT(id)); }

// Menu items, by id (matching the constants in Go).
static GtkWidget *dt_item(GtkWidget *menu, int id, const char *label) {
	GtkWidget *it = (label == NULL) ? gtk_separator_menu_item_new() : gtk_menu_item_new_with_label(label);
	if (label != NULL && id > 0) g_signal_connect(it, "activate", G_CALLBACK(dt_on_menu), GINT_TO_POINTER(id));
	gtk_menu_shell_append(GTK_MENU_SHELL(menu), it);
	if (id >= 0 && id < 16) dt_items[id] = it;
	return it;
}

void dt_tray(const char *icon) {
	dt_ind = app_indicator_new("droptrace", icon, APP_INDICATOR_CATEGORY_APPLICATION_STATUS);
	app_indicator_set_title(dt_ind, "DropTrace");
	GtkWidget *m = gtk_menu_new();
	gtk_widget_set_sensitive(dt_item(m, 1, "DropTrace"), FALSE); // the status line
	dt_item(m, -1, NULL);
	dt_item(m, 2, "Open dashboard");
	dt_item(m, 3, "Settings");
	dt_item(m, -1, NULL);
	dt_item(m, 4, "Save PDF report, last 24 hours...");
	dt_item(m, 5, "Save evidence ZIP, last 7 days...");
	dt_item(m, 6, "Open logs folder");
	dt_prof_menu = gtk_menu_new();
	gtk_menu_item_set_submenu(GTK_MENU_ITEM(dt_item(m, 14, "Profiles")), dt_prof_menu);
	dt_item(m, -1, NULL);
	gtk_widget_set_sensitive(dt_item(m, 7, "Service"), FALSE); // the service line
	dt_item(m, 8, "Start service (admin)");
	dt_item(m, 9, "Restart service (admin)");
	dt_item(m, 10, "Stop service (admin)");
	dt_item(m, -1, NULL);
	dt_item(m, 13, "Check for updates now");
	dt_item(m, 11, "Update available");
	dt_item(m, 12, "Quit (the service keeps running)");
	gtk_widget_show_all(m);
	app_indicator_set_menu(dt_ind, GTK_MENU(m));
	app_indicator_set_status(dt_ind, APP_INDICATOR_STATUS_ACTIVE);
}

void dt_set_tray(const char *icon, const char *tip) {
	if (dt_ind == NULL) return;
	app_indicator_set_icon_full(dt_ind, icon, tip);
	gtk_menu_item_set_label(GTK_MENU_ITEM(dt_items[1]), tip);
}

void dt_set_label(int id, const char *label) {
	if (id > 0 && id < 16 && dt_items[id] != NULL) gtk_menu_item_set_label(GTK_MENU_ITEM(dt_items[id]), label);
}
void dt_set_visible(int id, int on) {
	if (id > 0 && id < 16 && dt_items[id] != NULL) gtk_widget_set_visible(dt_items[id], on);
}

// The Profiles submenu is made again whenever the profiles change: emptied,
// then one radio item per profile (the monitored one ticked).
void dt_profiles_clear(void) {
	if (dt_prof_menu != NULL) gtk_container_foreach(GTK_CONTAINER(dt_prof_menu), (GtkCallback)gtk_widget_destroy, NULL);
}
void dt_profiles_add(int id, const char *label, int active) {
	if (dt_prof_menu == NULL) return;
	GtkWidget *it = gtk_check_menu_item_new_with_label(label);
	gtk_check_menu_item_set_draw_as_radio(GTK_CHECK_MENU_ITEM(it), TRUE);
	gtk_check_menu_item_set_active(GTK_CHECK_MENU_ITEM(it), active); // before the signal, so it doesn't fire
	g_signal_connect(it, "activate", G_CALLBACK(dt_on_menu), GINT_TO_POINTER(id));
	gtk_menu_shell_append(GTK_MENU_SHELL(dt_prof_menu), it);
	gtk_widget_show(it);
}

// Is there a tray to put the icon in? (Plain GNOME has none unless the
// AppIndicator extension is installed.)
int dt_has_tray(void) {
	GError *err = NULL;
	GDBusConnection *c = g_bus_get_sync(G_BUS_TYPE_SESSION, NULL, &err);
	if (c == NULL) {
		if (err) g_error_free(err);
		return 0;
	}
	gboolean has = FALSE;
	GVariant *r = g_dbus_connection_call_sync(c, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
		"NameHasOwner", g_variant_new("(s)", "org.kde.StatusNotifierWatcher"), G_VARIANT_TYPE("(b)"),
		G_DBUS_CALL_FLAGS_NONE, 1000, NULL, &err);
	if (r != NULL) {
		g_variant_get(r, "(b)", &has);
		g_variant_unref(r);
	}
	if (err) g_error_free(err);
	g_object_unref(c);
	return has ? 1 : 0;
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

// dt_set_app_id names the program after its app ID (io.github.paultizzone.DropTrace),
// so desktops match its windows to the .desktop file and icon. Call before gtk_init.
void dt_set_app_id(const char *id) {
    g_set_prgname(id);
}
