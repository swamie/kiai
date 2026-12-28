// Package ui holds the web page, embedded into the binary.
package ui

import "embed"

//go:embed index.html style.css app.js favicon.svg
var FS embed.FS
