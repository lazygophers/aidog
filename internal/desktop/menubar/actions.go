package menubar

// Actions are what the status item triggers; each runs on its own goroutine.
type Actions struct {
	// Click gets the item's frame: points, origin at the top left of the main screen.
	Click                   func(x, y, w, h float64)
	ToggleProxy, Show, Quit func()
}
