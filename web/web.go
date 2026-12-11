// Package web is the Helios app's own pages: the shell around the dashboard
// that the helios CLI serves, its styles, and its fonts.
package web

import "embed"

//go:embed *.html *.css *.js fonts/*.woff2
var FS embed.FS
