package server

import (
	"embed"
	"fmt"
	htmlTemplate "html/template"
	"io/fs"
	"strings"
	textTemplate "text/template"
)

// webFS holds the web UI templates shipped with this repository under web/.
// They are the same templates as the ones embedded in the
// github.com/dutchcoders/transfer.sh-web module, with the user-facing
// strings replaced by translation keys resolved at render time (see
// i18n.go). The module keeps providing the static assets (styles, scripts,
// images, fonts); these templates override the module's copies at startup.
//
//go:embed web
var webFS embed.FS

// parseEmbeddedTemplates registers the templates from webFS into the global
// html and text template sets.
func parseEmbeddedTemplates() error {
	return parseEmbeddedTemplatesInto(htmlTemplates, textTemplates)
}

// parseEmbeddedTemplatesInto registers the templates from webFS into the
// given html and text template sets. Templates with the same name that were
// parsed before (for example the copies from the transfer.sh-web module) are
// replaced, so this must run after they are loaded. Note that html/template
// refuses to parse into a set that has already executed, so this must run
// before the first request.
func parseEmbeddedTemplatesInto(html *htmlTemplate.Template, text *textTemplate.Template) error {
	entries, err := fs.ReadDir(webFS, "web")
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		data, err := fs.ReadFile(webFS, "web/"+name)
		if err != nil {
			return err
		}

		switch {
		case strings.HasSuffix(name, ".html"):
			if _, err := html.New(name).Parse(string(data)); err != nil {
				return fmt.Errorf("parsing embedded template %s: %w", name, err)
			}
		case strings.HasSuffix(name, ".txt"):
			if _, err := text.New(name).Parse(string(data)); err != nil {
				return fmt.Errorf("parsing embedded template %s: %w", name, err)
			}
		}
	}

	return nil
}
