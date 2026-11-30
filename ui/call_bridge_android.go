//go:build android

package ui

import "github.com/xmhrnx/giode/android"

// answerSystemCall tells Android's call system a ringing call was
// answered on the app's own screen, so its notification goes away.
func answerSystemCall(id string) error {
	return android.CallVoid("app/mssg/CallBridge", "answered", "(Ljava/lang/String;)V", id)
}
