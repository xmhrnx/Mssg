package ui

import (
	"github.com/xmhrnx/giode"

	"github.com/xmhrnx/mssg/internal/store"
)

// hiddenBubble stands in for a message the user deleted for themselves,
// with Restore to bring it back.
func (a *App) hiddenBubble(m store.Message, corners giode.Corners) giode.Element {
	st := giode.Styles{
		BorderRadii: corners, Padding: giode.Inset{Top: 6, Bottom: 6, Left: 12, Right: 6},
		BorderWidth: 1, BorderColor: "theme.border", Background: "theme.background",
		FlexDirection: giode.FlexDirectionRow, Align: giode.AlignCenter, Gap: 8,
	}
	restore := giode.Keyed("restore", m.ID, func() *giode.ButtonElement {
		id := m.ID
		return giode.Button("Restore", giode.Styles{Color: "theme.primary", Background: "theme.primary", BorderRadius: 10,
			FontSize: fsSmall, FontWeight: giode.FontWeightSemiBold, Padding: giode.SymmetricInset(10, 6)}).
			Variant(giode.VariantGhost).Icon(icon("refresh-cw", 14, "theme.primary")).
			OnClick(func() {
				go func() {
					if err := a.svc.Restore(id); err != nil {
						a.g.Post(func() { a.toastError(err) })
					}
				}()
			})
	})
	return giode.Box(st,
		icon("trash-2", 14, "theme.muted"),
		giode.Text("You deleted this message", giode.Styles{FontSize: fsSmall + 1, FontStyle: giode.FontStyleItalic, Color: "theme.muted"}),
		restore,
	)
}
