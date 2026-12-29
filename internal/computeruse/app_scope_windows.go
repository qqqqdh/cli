package computeruse

// Excel exposes a virtual worksheet grid. Limit the adapter to the status
// bar rather than claiming to inspect every cell. Never descend into sliders.
func appScope(app string) func(*object, int, bool) (bool, bool) {
	if app != "excel.exe" {
		return nil
	}
	return func(node *object, depth int, inside bool) (bool, bool) {
		if inside {
			return false, false
		}
		if node.number(21) == 50017 {
			return true, true
		}
		// Restrict to Office command panes, irrespective of UI language.
		if depth == 0 {
			return false, node.label(30) == "EXCEL2"
		}
		if node.label(30) == "MsoWorkPane" && node.label(23) == "Ribbon" {
			return false, false
		}
		return false, true
	}
}
