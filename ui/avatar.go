package ui

import (
	"github.com/xmhrnx/giode"
	"github.com/xmhrnx/giode/styles/properties"
)

// avatarView draws a contact's picture, or initials.
func (a *App) avatarView(name string, picture []byte, size int) giode.Element {
	av := giode.Avatar(name, giode.Styles{Width: properties.Width(size)})
	if img := a.images.FromBytes(picture); img != nil {
		av.Image(img)
	}
	return av
}
