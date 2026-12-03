package app.mssg;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.os.Build;
import android.os.Bundle;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowInsetsController;

// SystemBars keeps the status and navigation bar icons readable against
// the app's own theme rather than the phone's: dark icons over a light
// app, light icons over a dark one, re-applied whenever the app comes
// back, since views that set legacy flags can reset them.
public final class SystemBars {
	private SystemBars() {}

	private static Activity activity;
	private static boolean light;
	private static boolean registered;

	public static synchronized void setLight(Context ctx, boolean isLight) {
		light = isLight;
		if (!registered && ctx.getApplicationContext() instanceof Application) {
			registered = true;
			((Application) ctx.getApplicationContext()).registerActivityLifecycleCallbacks(new Application.ActivityLifecycleCallbacks() {
				public void onActivityCreated(Activity a, Bundle b) { activity = a; }
				public void onActivityStarted(Activity a) { activity = a; }
				public void onActivityResumed(Activity a) { activity = a; applyLater(); }
				public void onActivityPaused(Activity a) {}
				public void onActivityStopped(Activity a) {}
				public void onActivitySaveInstanceState(Activity a, Bundle b) {}
				public void onActivityDestroyed(Activity a) { if (activity == a) activity = null; }
			});
		}
		applyLater();
	}

	private static void applyLater() {
		final Activity a = activity;
		if (a == null) {
			return;
		}
		a.runOnUiThread(new Runnable() { public void run() { apply(a); } });
		// Again after the view's own updates of the same frame.
		a.getWindow().getDecorView().postDelayed(new Runnable() { public void run() { apply(a); } }, 300);
	}

	private static void apply(Activity a) {
		if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) {
			return;
		}
		Window w = a.getWindow();
		boolean l = light;
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
			WindowInsetsController c = w.getInsetsController();
			if (c != null) {
				int mask = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
				c.setSystemBarsAppearance(l ? mask : 0, mask);
			}
		}
		int flags = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			flags |= View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
		}
		setFlags(w.getDecorView(), flags, l);
	}

	// setFlags sets or clears the legacy light-bar flags on every view
	// that has legacy flags of its own, so none of them overrides.
	private static void setFlags(View v, int flags, boolean on) {
		int cur = v.getSystemUiVisibility();
		int next = on ? (cur | flags) : (cur & ~flags);
		if (next != cur) {
			v.setSystemUiVisibility(next);
		}
		if (v instanceof ViewGroup) {
			ViewGroup g = (ViewGroup) v;
			for (int i = 0; i < g.getChildCount(); i++) {
				setFlags(g.getChildAt(i), flags, on);
			}
		}
	}
}
