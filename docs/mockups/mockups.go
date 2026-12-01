// Package mockups embeds the static HTML prototype of the web front end
// (#62) so that "fh mockup" can serve it.
package mockups

import "embed"

// FS holds the prototype's pages, stylesheet, script and text files.
//
//go:embed *.html *.css *.js *.txt
var FS embed.FS
