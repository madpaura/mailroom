package app

// Note is something the user should hear about.
type Note struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"` // where a click leads, such as #/f/1
	Tag   string `json:"tag"` // a later note with the same tag replaces an earlier one
}

// Notify tells every open window.
func (a *App) Notify(n Note) { a.Event("notice", n.Title+". "+n.Body) }
