//go:build !android

package ui

// answerSystemCall has nothing to do where the app shows its own call
// screen only.
func answerSystemCall(string) error { return nil }
