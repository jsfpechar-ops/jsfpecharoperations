package inbox

import (
	"embed"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
)

//go:embed i18n.json
var inboxI18nJSON []byte

var inboxCatalog = hostweb.Load(inboxI18nJSON)

//go:embed templates/*.tmpl
var inboxTemplateFS embed.FS

var inboxTemplates = layout.MustParse(inboxCatalog, inboxTemplateFS, "templates/*.tmpl")
