package notify

import _ "embed"

// JS is the bell and the device switch; CSS, their style; SW, the service
// worker. The application serves JS and CSS as static files and SW at /sw.js,
// with the header "Service-Worker-Allowed: /" and without a long cache (the
// browser asks for it again to know whether it changed).
var (
	//go:embed notify.js
	JS []byte
	//go:embed notify.css
	CSS []byte
	//go:embed sw.js
	SW []byte
)
