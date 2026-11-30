package app.mssg;

import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Map;

// CallBridge answers a ringing system call from inside the app. Giode's
// telecom package only learns of answers made on the system's call
// notification; a call answered on the app's own screen would keep
// ringing there. This finds giode's connection for the call and answers
// it, which stops the ringing, removes the notification and makes the
// call active.
public final class CallBridge {
	private CallBridge() {}

	public static void answered(String id) {
		try {
			Class<?> t = Class.forName("org.giode.telecom.telecom_android");
			Field f = t.getDeclaredField("connections");
			f.setAccessible(true);
			Object map = f.get(null);
			Object c;
			synchronized (map) {
				c = ((Map<?, ?>) map).get(id);
			}
			if (c != null) {
				Method answer = c.getClass().getMethod("onAnswer");
				answer.setAccessible(true);
				answer.invoke(c);
				return;
			}
		} catch (Throwable ignored) {
			// Fall through to at least silence the notification.
		}
		try {
			Class<?> t = Class.forName("org.giode.telecom.telecom_android");
			Method stop = t.getDeclaredMethod("stopRinging");
			stop.setAccessible(true);
			stop.invoke(null);
		} catch (Throwable ignored) {
		}
	}
}
