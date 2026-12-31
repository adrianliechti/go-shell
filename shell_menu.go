package shell

// MenuItem describes an application command in a native menu. A separator
// ignores all other fields.
//
// Symbol and Glyph put an icon before the title, in its color, from the icons
// that macOS and Windows have for this. Each platform ignores the other's
// field, and macOS a symbol that it does not know.
type MenuItem struct {
	Title     string `json:"title,omitempty"`
	Command   string `json:"command,omitempty"`
	Symbol    string `json:"symbol,omitempty"` // macOS: name in SF Symbols, such as "doc.on.doc"
	Glyph     string `json:"glyph,omitempty"`  // Windows: character of Segoe Fluent Icons, such as "\uE8C8"
	Key       string `json:"key,omitempty"`
	Shift     bool   `json:"shift,omitempty"`
	Alt       bool   `json:"alt,omitempty"`
	Control   bool   `json:"control,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
	Separator bool   `json:"separator,omitempty"`
}
