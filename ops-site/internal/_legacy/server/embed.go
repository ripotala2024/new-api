package server

import "embed"

//go:embed all:web_dist
var WebDist embed.FS
