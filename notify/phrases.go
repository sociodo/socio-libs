package notify

import (
	"encoding/json"
	"fmt"
)

// Phrases are the words of the bell and the device switch. An empty one is
// English.
type Phrases struct {
	Label      string // "Notices": the bell and its panel
	Nothing    string // "nothing new": what a screen reader hears without any
	Unseen     string // "%d unseen": the same with some; exactly one %d
	Loading    string // "Loading…"
	LoadFailed string // "The notices could not be loaded."
	All        string // "See all notices →"

	// The device switch.
	On          string // this device gets them
	Off         string // it does not
	Enable      string // the button to turn it on
	Disable     string // the button to turn it off
	Denied      string // the person blocked them in the browser
	IOS         string // iPhone: it has to be added to the home screen first
	Unsupported string // this browser cannot
	Failed      string // it could not be turned on
}

func or(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

func (p Phrases) withDefaults() Phrases {
	return Phrases{
		Label:       or(p.Label, "Notices"),
		Nothing:     or(p.Nothing, "nothing new"),
		Unseen:      or(p.Unseen, "%d unseen"),
		Loading:     or(p.Loading, "Loading…"),
		LoadFailed:  or(p.LoadFailed, "The notices could not be loaded."),
		All:         or(p.All, "See all notices →"),
		On:          or(p.On, "This device gets the notices, even with the app closed."),
		Off:         or(p.Off, "Get the notices on this device even with the app closed."),
		Enable:      or(p.Enable, "Notify me on this device"),
		Disable:     or(p.Disable, "Stop notifying me here"),
		Denied:      or(p.Denied, "You blocked this app's notifications. To get them, allow them in the browser's settings."),
		IOS:         or(p.IOS, "On an iPhone: tap Share and then “Add to Home Screen”. Open the app from that icon and turn the notices on here."),
		Unsupported: or(p.Unsupported, "This browser cannot get notifications."),
		Failed:      or(p.Failed, "It could not be turned on. Try again."),
	}
}

// data is what the JS needs, for a data- attribute.
func (p Phrases) data() string {
	p = p.withDefaults()
	b, _ := json.Marshal(map[string]string{ // strings only: it cannot fail
		"label": p.Label, "nothing": p.Nothing, "unseen": p.Unseen, "loadFailed": p.LoadFailed,
		"on": p.On, "off": p.Off, "enable": p.Enable, "disable": p.Disable, "denied": p.Denied,
		"ios": p.IOS, "unsupported": p.Unsupported, "failed": p.Failed,
	})
	return string(b)
}

func (p Phrases) aria(count int) string {
	p = p.withDefaults()
	if count == 0 {
		return p.Label + ": " + p.Nothing
	}
	return p.Label + ": " + fmt.Sprintf(p.Unseen, count)
}
