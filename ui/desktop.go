package ui

import (
	"fmt"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/assets"
)

// isDesktop reports a computer: the window gets its own title bar, a
// tray icon and a two-pane layout.
func isDesktop() bool { return giode.IsPlatform(giode.PlatformDesktop) }

// setupDesktop builds the title bar and the tray icon.
func (a *App) setupDesktop() {
	if !isDesktop() {
		return
	}
	variant := giode.TitleBarSystemVariant()
	a.titleBar = giode.TitleBar(a.g, "Mssg", giode.Styles{
		Background: "theme.background", Color: "theme.text", BorderWidth: 1, BorderColor: hairline,
		FontWeight: giode.FontWeightSemiBold,
	}).Variant(variant).Icon(logoMark(18))
	if giode.TraySupported() {
		a.g.Tray().SetIcon(assets.Icon).SetTooltip("Mssg").SetMenu(
			giode.TrayAction("Open Mssg", a.g.ShowWindow),
			giode.TraySeparator(),
			giode.TrayAction("Quit", a.g.Quit),
		)
	}
}

// updateTray shows the unread count on the tray icon.
func (a *App) updateTray() {
	if !isDesktop() || !giode.TraySupported() {
		return
	}
	unread := 0
	for _, c := range a.contacts {
		unread += c.Unread
	}
	tip, title := "Mssg", ""
	if unread > 0 {
		tip, title = fmt.Sprintf("Mssg: %d unread", unread), fmt.Sprint(unread)
	}
	if tip != a.trayTip {
		a.trayTip = tip
		a.g.Tray().SetTooltip(tip).SetTitle(title)
	}
}
