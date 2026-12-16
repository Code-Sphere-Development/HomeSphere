package dashboards

// The Karte dashboard is one large map widget (map): the list of people and
// zones next to it (above the list on phones) belongs to the widget. Every
// viewer gets the same layout; what the widget shows follows the viewer's
// rights (devices with a location, zones). On tablets and desktops the grid
// scales its rows to the window (fit), so the map fills the page; phones
// scroll: the map on top at a fixed height, the list below.
var genMap = generated{"map", tileSize{Size{4, 12}, Size{8, 9}, Size{12, 9}}}

func generateMap(ff FormFactor) LayoutV2 {
	cols := Columns(ff)
	sz := genMap.size.of(ff)
	secs := []SectionV2{{ID: "s1", Widgets: []WidgetV2{{ID: "w1", Type: genMap.typ, W: min(sz.W, cols), H: sz.H}}}}
	return Place(singleTab(ff != FFPhone, secs), cols)
}
