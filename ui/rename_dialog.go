package ui

import (
	"github.com/xmhrnx/giode"
)

// renameDialog sets what the user calls a contact ("Mom").
type renameDialog struct {
	a      *App
	open   bool
	peer   string
	field  *giode.InputElement
	dialog *giode.DialogElement
	save   *giode.ButtonElement
	reset  *giode.ButtonElement
	cancel *giode.ButtonElement
}

func newRenameDialog(a *App) *renameDialog {
	d := &renameDialog{a: a}
	d.field = textField("Name").Submit(func(string) { d.apply(d.field.Text()) })
	d.save = giode.Button("Save", giode.Styles{Background: "theme.primary", Color: "#FFFFFF", BorderRadius: 12}).OnClick(func() { d.apply(d.field.Text()) })
	d.reset = giode.Button("Use their name", giode.Styles{Color: "theme.text", BorderRadius: 12}).Variant(giode.VariantGhost).OnClick(func() { d.apply("") })
	d.cancel = giode.Button("Cancel", giode.Styles{Color: "theme.muted", BorderRadius: 12}).Variant(giode.VariantGhost).OnClick(func() { d.open = false })
	d.dialog = giode.Dialog(&d.open, func() giode.Element {
		chosen := d.a.chosenNames[d.peer]
		return giode.Stack(giode.Styles{Gap: 14, MaxWidth: 340, Width: -1},
			text("Name this contact", fsTitle, "theme.text", giode.FontWeightSemiBold),
			text("Only you see this name. They call themselves “"+chosen+"”.", fsSmall+1, "theme.muted"),
			d.field,
			giode.Row(giode.Styles{Gap: 4, Justify: giode.JustifyEnd, Width: -1}, d.reset, d.cancel, d.save))
	}, giode.Styles{Background: "theme.surface", BorderRadius: 18})
	return d
}

func (d *renameDialog) show(peer string) {
	d.peer = peer
	c, _ := d.a.contactByID(peer)
	d.field.SetText(c.Name)
	d.open = true
	d.field.Focus()
}

func (d *renameDialog) apply(name string) {
	d.open = false
	peer := d.peer
	go func() {
		err := d.a.svc.SetNickname(peer, name)
		d.a.g.Post(func() { d.a.toastError(err) })
	}()
}

func (d *renameDialog) view() giode.Element { return d.dialog }
