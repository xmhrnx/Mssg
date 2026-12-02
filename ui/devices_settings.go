package ui

import (
	"time"

	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/store"
)

// devicesSettings lists the account's devices: link another, or remove
// one.
type devicesSettings struct {
	a       *App
	list    store.DeviceList
	add     *giode.ButtonElement
	confirm *confirmDialog
}

func newDevicesSettings(a *App) *devicesSettings {
	d := &devicesSettings{a: a, confirm: newConfirmDialog()}
	d.add = secondaryButton("Link a device", func() { a.linkApproval.show() }).Icon(icon("plus", 18, "theme.text"))
	return d
}

func (d *devicesSettings) reload() {
	if d.a.svc != nil {
		d.list = d.a.svc.OwnDevices()
	}
}

func (d *devicesSettings) remove(dev store.Device) {
	d.confirm.ask("Remove "+deviceLabel(dev.Name)+"?",
		"It stops getting your messages and its copy of your chats is deleted the next time it's online.", "Remove", func() {
			id := dev.ID
			go func() {
				err := d.a.svc.RemoveDevice(id)
				d.a.g.Post(func() {
					if err != nil {
						d.a.toastError(err)
						return
					}
					d.reload()
				})
			}()
		})
}

func (d *devicesSettings) row(dev store.Device) giode.Element {
	self := dev.ID == d.a.svc.DeviceID()
	ic := "smartphone"
	if dev.Name != "" && !isPhoneName(dev.Name) {
		ic = "monitor"
	}
	sub := "Linked"
	if dev.Added > 0 {
		sub = "Linked " + listTime(time.Unix(dev.Added, 0))
	}
	if self {
		sub = "This device"
	}
	row := []giode.Element{
		giode.Box(giode.Styles{Width: 38, Height: 38, BorderRadius: 12, Background: "theme.raised", Align: giode.AlignCenter, Justify: giode.JustifyCenter},
			icon(ic, 18, "theme.primary")),
		giode.Stack(giode.Styles{Gap: 2, FlexGrow: 1},
			line(deviceLabel(dev.Name), fsBody, "theme.text", giode.FontWeightMedium),
			line(sub, fsSmall, "theme.muted")),
	}
	if !self {
		dv := dev
		row = append(row, giode.Keyed("device-remove", dev.ID, func() *giode.IconButtonElement {
			return iconButton("trash-2", 18, "Remove device", func() { d.remove(dv) })
		}))
	}
	return giode.Row(giode.Styles{Width: -1, Gap: 12, Align: giode.AlignCenter, Padding: giode.SymmetricInset(0, 10), Wrap: giode.WrapNoWrap}, row...)
}

func (d *devicesSettings) view() giode.Element {
	if len(d.list.Devices) == 0 {
		d.reload()
	}
	items := []giode.Element{
		giode.Box(giode.Styles{Width: -1, Padding: giode.Inset{Top: 12}},
			text("Use your account on your phone, computer and tablet. Messages and calls reach all of them; a new device is added only when one of yours approves it.", fsSmall, "theme.muted")),
	}
	for _, dev := range d.list.Devices {
		items = append(items, d.row(dev))
	}
	items = append(items, giode.Box(giode.Styles{Width: -1, Padding: giode.Inset{Top: 4, Bottom: 12}}, d.add))
	return section("LINKED DEVICES", giode.Stack(giode.Styles{Width: -1, Gap: 2}, items...))
}
