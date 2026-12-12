package main

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// methodColor is the dot color Postman gives each HTTP method.
func methodColor(method string) gfx.Color {
	switch method {
	case "GET":
		return gfx.RGB24(0x2ea44f)
	case "POST":
		return gfx.RGB24(0xe8862e)
	case "PUT":
		return gfx.RGB24(0x3b82d6)
	case "PATCH":
		return gfx.RGB24(0x18a8a0)
	case "DELETE":
		return gfx.RGB24(0xe5484d)
	}
	return gfx.RGB24(0x8b8f98)
}

// dotIcon is a filled circle in a 24-unit view box: the marker beside each
// HTTP method in the select's trigger and options.
func dotIcon(color gfx.Color) gfx.Icon {
	const k = 0.55228 // a circle is four cubic Béziers
	const cx, r = float32(12), float32(6)
	return gfx.Icon{
		ViewBox: 24,
		Layers: []gfx.IconLayer{{
			Fill: color,
			Commands: []gfx.PathCommand{
				gfx.MoveTo(cx, cx-r),
				gfx.CubicTo(cx+k*r, cx-r, cx+r, cx-k*r, cx+r, cx),
				gfx.CubicTo(cx+r, cx+k*r, cx+k*r, cx+r, cx, cx+r),
				gfx.CubicTo(cx-k*r, cx+r, cx-r, cx+k*r, cx-r, cx),
				gfx.CubicTo(cx-r, cx-k*r, cx-k*r, cx-r, cx, cx-r),
				gfx.ClosePath(),
			},
		}},
	}
}

// methodIcons is one dot per httpMethods entry, built once: icons are
// immutable values, so a paint allocates nothing.
var methodIcons = func() []gfx.Icon {
	icons := make([]gfx.Icon, len(httpMethods))
	for i, method := range httpMethods {
		icons[i] = dotIcon(methodColor(method))
	}
	return icons
}()

// emptyState paints a centered icon badge over a title and a hint, for the
// lists and panels that start out empty.
func emptyState(c ui.C, theme *ui.Theme, glyph gfx.Icon, title, hint string) {
	ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
		ui.Row(c).Size(44, 44).Radius(22).Background(theme.Muted).Center().Children(func() {
			ui.Icon(c, glyph)
		})
		ui.Text(c, title).FontSize(14)
		ui.Text(c, hint).Muted().FontSize(12)
	})
}

// addRow paints the Postman-style + row under a key-value table: a full-width
// clickable row with a plus glyph that appends an entry.
func addRow(c ui.C, theme *ui.Theme, label string, add func()) {
	row := ui.Row(c).PadX(4).PadY(6).Gap(8).Items(ui.Center).
		Hit(ui.ID(c), label).
		Radius(theme.Metrics.RadiusControl).
		Hover(ui.Look{}.Background(theme.Hover)).
		Children(func() {
			ui.Icon(c, icoPlus)
			ui.Text(c, label).FontSize(13)
		})
	if row.Clicked() {
		c.After(add)
	}
}
