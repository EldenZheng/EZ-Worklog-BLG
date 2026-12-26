package glfw

// WorklogBackdrop says the window leaves its background clear for what Windows
// draws behind it (worklog_mica_windows.go), so Capture and WorklogPaintAhead
// hand back a picture with gaps in it and its true alpha.
func (c *glCanvas) WorklogBackdrop() bool {
	painter, ok := c.Painter().(interface{ WorklogBackdrop() bool })
	return ok && painter.WorklogBackdrop()
}
