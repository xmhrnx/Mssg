// Command mssg is a decentralized, end-to-end encrypted messenger:
// contacts meet once through a magic wormhole code, then message, share
// files and call each other peer to peer.
package main

import (
	"image"
	"log"

	_ "gioui.org/app/permission/camera"
	_ "gioui.org/app/permission/microphone"
	_ "gioui.org/app/permission/networkstate"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/assets"
	"github.com/xmhrnx/mssg/ui"
)

func main() {
	if err := ui.Setup(); err != nil {
		log.Fatal(err)
	}
	root := ui.New()
	desktop := giode.IsPlatform(giode.PlatformDesktop)
	app := giode.New(giode.Config{
		Title:       "Mssg",
		Icon:        assets.Icon,
		Size:        image.Pt(1080, 760),
		MinSize:     image.Pt(360, 520),
		Resizable:   true,
		Frameless:   desktop, // the app draws its own title bar
		Center:      true,
		CloseToTray: desktop, // keeps receiving with the window closed; Settings turns it off
		StartInTray: giode.StartInTrayAtLogin,
		Background:  "theme.background",
		// The app's own setting decides; "System" follows the phone.
		OnSystemThemeChange: root.OnSystemThemeChange,
		OnBackground:        root.OnBackground,
		OnForeground:        root.OnForeground,
		OnOpenURL:           root.OnOpenURL,
		SingleInstanceLock: &giode.SingleInstanceLock{
			UniqueID: "6d3f0b7e-2c1a-4f7e-9a51-mssg-desktop",
		},
	})
	root.Attach(app)
	if err := app.Run(root.View); err != nil {
		log.Fatal(err)
	}
}
