//go:build android

package ui

import "github.com/xmhrnx/giode/android"

// setLightBars makes the status and navigation bar icons dark (over a
// light app) or light (over a dark one).
func setLightBars(light bool) {
	go android.CallVoid("app/mssg/SystemBars", "setLight", "(Landroid/content/Context;Z)V", android.Context(), light)
}
