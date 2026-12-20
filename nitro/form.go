package nitro

// Field is the view of a form field — what the ui.FormField component renders.
type Field struct {
	Name        string
	Label       string
	Type        string // text | email | tel | number | date | checkbox | select | textarea
	Value       string
	Placeholder string
	Required    bool
	Checked     bool     // for checkbox
	Options     []Option // for select
	Error       string
	Step        string // for number (e.g. "0.01")
	Help        string
	// Datalist — native suggestions (<datalist>) for text inputs.
	Datalist []string
	// Attrs are extra attributes for the widget (e.g. Alpine: x-model, @change).
	// The values are escaped; the NAMES are written as-is, so they must be
	// constants in your code, never anything a user sent.
	Attrs map[string]any
}

// Errors collects validation errors by field ("" = general error).
type Errors map[string]string

func (e Errors) Any() bool { return len(e) > 0 }

func (e Errors) Get(field string) string { return e[field] }
