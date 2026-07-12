package portal

import _ "embed"

//go:embed ui/index.html
var indexHTML []byte

//go:embed ui/view.html
var viewHTML []byte
