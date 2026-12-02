package ui

import "github.com/xmhrnx/giode"

// confirmDialog asks before something that can't be undone.
type confirmDialog struct {
	open        bool
	title, body string
	run         func()
	dialog      *giode.DialogElement
	yes, no     *giode.ButtonElement
}

func newConfirmDialog() *confirmDialog {
	d := &confirmDialog{}
	d.yes = giode.Button("Delete", giode.Styles{Background: "theme.danger", Color: "#FFFFFF", BorderRadius: 12}).OnClick(func() {
		d.open = false
		if d.run != nil {
			d.run()
		}
	})
	d.no = giode.Button("Cancel", giode.Styles{Color: "theme.text", BorderRadius: 12}).Variant(giode.VariantGhost).OnClick(func() { d.open = false })
	d.dialog = giode.Dialog(&d.open, func() giode.Element {
		return giode.Stack(giode.Styles{Gap: 14, MaxWidth: 340},
			text(d.title, fsTitle, "theme.text", giode.FontWeightSemiBold),
			text(d.body, fsSmall+1, "theme.muted"),
			giode.Row(giode.Styles{Gap: 8, Justify: giode.JustifyEnd, Width: -1}, d.no, d.yes))
	}, giode.Styles{Background: "theme.surface", BorderRadius: 18})
	return d
}

// ask shows the dialog; action labels the confirming button.
func (d *confirmDialog) ask(title, body, action string, run func()) {
	d.title, d.body, d.run = title, body, run
	d.yes.Label(action)
	d.open = true
}

func (d *confirmDialog) view() giode.Element { return d.dialog }
