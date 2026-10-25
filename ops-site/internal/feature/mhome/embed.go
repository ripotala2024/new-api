package mhome

import _ "embed"

//go:embed ui/index.html
var indexHTML []byte

//go:embed ui/monitor.html
var monitorHTML []byte
