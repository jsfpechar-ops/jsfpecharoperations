package public

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

//go:embed content/*.json
var contentFS embed.FS

type richGuideFile struct {
	Guides []richGuide `json:"guides"`
}

type richGuide struct {
	Slug           string          `json:"slug"`
	Category       string          `json:"category"`
	Updated        string          `json:"updated"`
	ReadingMinutes int             `json:"reading_minutes"`
	Featured       bool            `json:"featured"`
	CS             richGuideLocale `json:"cs"`
	EN             richGuideLocale `json:"en"`
}

type richGuideLocale struct {
	Title         string        `json:"title"`
	Description   string        `json:"description"`
	Eyebrow       string        `json:"eyebrow"`
	Lede          string        `json:"lede"`
	OfficialURL   string        `json:"official_url"`
	OfficialLabel string        `json:"official_label"`
	CTATitle      string        `json:"cta_title"`
	CTABody       string        `json:"cta_body"`
	Sections      []richSection `json:"sections"`
	Checklist     []string      `json:"checklist"`
	FAQs          []guideFAQ    `json:"faqs"`
}

type richSection struct {
	ID         string        `json:"id"`
	Heading    string        `json:"heading"`
	Paragraphs []string      `json:"paragraphs"`
	Bullets    []string      `json:"bullets"`
	Steps      []string      `json:"steps"`
	Table      *guideTable   `json:"table"`
	Callout    *guideCallout `json:"callout"`
	Links      []guideLink   `json:"links"`
}

type guideTable struct {
	Caption string     `json:"caption"`
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

type guideCallout struct {
	Tone  string `json:"tone"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type guideLink struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}

type guideFAQ struct {
	Q string `json:"q"`
	A string `json:"a"`
}

type guideCard struct {
	Slug        string
	Category    string
	CategoryLbl string
	Updated     string
	ReadMins    string
	Featured    bool
	Title       string
	Description string
	Eyebrow     string
}

type jsonBlock struct {
	ExtraJSON string
}

type guideCategory struct {
	Key    string
	Label  string
	Active bool
}

var guideCategoryOrder = []string{"", "ubyport", "eturista", "stay-fee", "guestbook", "automation"}

var (
	richGuides      []richGuide
	richGuidesByKey map[string]richGuide
)

func init() {
	richGuides, richGuidesByKey = loadRichGuides()
}

func loadRichGuides() ([]richGuide, map[string]richGuide) {
	files, err := fs.Glob(contentFS, "content/guides_*.json")
	if err != nil {
		panic("public: glob content/guides_*.json: " + err.Error())
	}
	sort.Strings(files)
	ordered := make([]string, 0, len(files))
	seen := map[string]bool{}
	for _, preferred := range []string{"content/guides_core.json", "content/guides_growth.json"} {
		for _, f := range files {
			if f == preferred {
				ordered = append(ordered, f)
				seen[f] = true
			}
		}
	}
	for _, f := range files {
		if !seen[f] {
			ordered = append(ordered, f)
		}
	}

	var list []richGuide
	bySlug := map[string]richGuide{}
	for _, path := range ordered {
		raw, err := fs.ReadFile(contentFS, path)
		if err != nil {
			panic("public: read " + path + ": " + err.Error())
		}
		var gf richGuideFile
		if err := json.Unmarshal(raw, &gf); err != nil {
			var arr []richGuide
			if err2 := json.Unmarshal(raw, &arr); err2 != nil {
				panic("public: parse " + path + ": " + err.Error())
			}
			gf.Guides = arr
		}
		for _, g := range gf.Guides {
			if g.Slug == "" {
				continue
			}
			if _, exists := bySlug[g.Slug]; exists {
				continue
			}
			if g.ReadingMinutes <= 0 {
				g.ReadingMinutes = 5
			}
			list = append(list, g)
			bySlug[g.Slug] = g
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Updated != list[j].Updated {
			return list[i].Updated > list[j].Updated
		}
		return list[i].Slug < list[j].Slug
	})
	return list, bySlug
}

func normalizeGuideLang(lang string) string {
	if lang == "en" {
		return "en"
	}
	return "cs"
}

func (g richGuide) locale(lang string) (richGuideLocale, bool) {
	if normalizeGuideLang(lang) == "en" && g.EN.Title != "" {
		return g.EN, true
	}
	if g.CS.Title != "" {
		return g.CS, true
	}
	if g.EN.Title != "" {
		return g.EN, true
	}
	return richGuideLocale{}, false
}

// RichGuideSlugs returns all guide slugs in deterministic order.
func RichGuideSlugs() []string {
	out := make([]string, 0, len(richGuides))
	for _, g := range richGuides {
		out = append(out, g.Slug)
	}
	return out
}

// RichGuideUpdated returns the ISO last-updated date for a guide slug, or "".
func RichGuideUpdated(slug string) string {
	if g, ok := richGuidesByKey[slug]; ok {
		return g.Updated
	}
	return ""
}

// LookupRichGuide resolves a guide and its localized content (falling back to cs/en).
func LookupRichGuide(slug, lang string) (richGuide, richGuideLocale, bool) {
	g, ok := richGuidesByKey[slug]
	if !ok {
		return richGuide{}, richGuideLocale{}, false
	}
	loc, ok := g.locale(lang)
	return g, loc, ok
}

func toGuideCard(g richGuide, lang string) guideCard {
	l := normalizeGuideLang(lang)
	loc, _ := g.locale(l)
	catKey := "guides.cat." + g.Category
	catLbl := mtrLang(l, catKey)
	if catLbl == catKey {
		catLbl = g.Category
	}
	return guideCard{
		Slug:        g.Slug,
		Category:    g.Category,
		CategoryLbl: catLbl,
		Updated:     g.Updated,
		ReadMins:    strconv.Itoa(g.ReadingMinutes),
		Featured:    g.Featured,
		Title:       loc.Title,
		Description: loc.Description,
		Eyebrow:     loc.Eyebrow,
	}
}

// FeaturedGuides returns up to limit featured guides for lang.
func FeaturedGuides(lang string, limit int) []guideCard {
	if limit <= 0 {
		return nil
	}
	var out []guideCard
	for _, g := range richGuides {
		if g.Featured {
			out = append(out, toGuideCard(g, lang))
			if len(out) >= limit {
				return out
			}
		}
	}
	if len(out) < limit {
		for _, g := range richGuides {
			if !g.Featured {
				out = append(out, toGuideCard(g, lang))
				if len(out) >= limit {
					break
				}
			}
		}
	}
	return out
}

// AllGuideCards returns guide cards for lang, optionally filtered by category.
func AllGuideCards(lang, category string) []guideCard {
	cat := strings.TrimSpace(category)
	var out []guideCard
	for _, g := range richGuides {
		if cat != "" && g.Category != cat {
			continue
		}
		out = append(out, toGuideCard(g, lang))
	}
	return out
}

func relatedGuideCards(current richGuide, lang string, limit int) []guideCard {
	var sameCat, other []guideCard
	for _, g := range richGuides {
		if g.Slug == current.Slug {
			continue
		}
		c := toGuideCard(g, lang)
		if g.Category == current.Category {
			sameCat = append(sameCat, c)
		} else {
			other = append(other, c)
		}
	}
	all := append(sameCat, other...)
	if len(all) > limit {
		return all[:limit]
	}
	return all
}

// resolveSignupHref builds a signed /signup link preserving UTM/click params
// and applying default utm_source/utm_campaign when absent.
func resolveSignupHref(cfg config, getenv func(string) string, lang string, q url.Values, utmSource, utmCampaign string) string {
	if !cfg.SignupEnabled {
		return ""
	}
	merged := url.Values{}
	for k, vals := range q {
		cp := make([]string, len(vals))
		copy(cp, vals)
		merged[k] = cp
	}
	if merged.Get("utm_source") == "" && utmSource != "" {
		merged.Set("utm_source", utmSource)
	}
	if merged.Get("utm_campaign") == "" && utmCampaign != "" {
		merged.Set("utm_campaign", utmCampaign)
	}
	if getenv != nil {
		if secret, err := secure.LoadSecret(getenv); err == nil && secret != "" {
			return signupHref(secret, lang, merged, nowFunc())
		}
	}
	return "/signup?lang=" + url.QueryEscape(lang)
}

func parseMarketingTemplate(name string) *template.Template {
	files := append(append([]string{}, pageShared...), "templates/pages/"+name+".tmpl")
	return template.Must(template.New(name+".tmpl").ParseFS(pagesFS, files...))
}

var (
	guidesHubTmpl    = parseMarketingTemplate("guides_hub")
	commercialTmpl   = parseMarketingTemplate("commercial")
	deadlineToolTmpl = parseMarketingTemplate("deadline_tool")
)

func breadcrumbJSON(base string, crumbs [][2]string) string {
	items := make([]any, 0, len(crumbs))
	for i, c := range crumbs {
		items = append(items, map[string]any{
			"@type":    "ListItem",
			"position": i + 1,
			"name":     c[0],
			"item":     base + c[1],
		})
	}
	return pyJSON(map[string]any{
		"@context":        "https://schema.org",
		"@type":           "BreadcrumbList",
		"itemListElement": items,
	})
}

func faqSchemaJSON(faqs []guideFAQ) string {
	items := make([]any, 0, len(faqs))
	for _, f := range faqs {
		items = append(items, map[string]any{
			"@type":          "Question",
			"name":           f.Q,
			"acceptedAnswer": map[string]any{"@type": "Answer", "text": f.A},
		})
	}
	return pyJSON(map[string]any{
		"@context":   "https://schema.org",
		"@type":      "FAQPage",
		"mainEntity": items,
	})
}

func isValidCategory(cat string) bool {
	for _, c := range guideCategoryOrder {
		if c == cat {
			return true
		}
	}
	return false
}

// --- Guides Hub (/pruvodce) ---

type guidesHubData struct {
	*pg
	ActiveCategory string
	Categories     []guideCategory
	FeaturedCards  []guideCard
	Cards          []guideCard
	JSONBlocks     []jsonBlock
}

// GuidesHubHandler serves GET /pruvodce (filterable by ?cat=...).
func GuidesHubHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig(d.Getenv)
		lang := resolveLang(r, d.SignedIn)
		p := newPG("/pruvodce", lang, cfg)
		p.Active, p.SwitchPath = "guides", "/pruvodce"
		p.headLinks(r)
		p.SignupHref = resolveSignupHref(cfg, d.Getenv, routeLang(r), r.URL.Query(), "guides", "guides_hub")

		cat := strings.TrimSpace(r.URL.Query().Get("cat"))
		if !isValidCategory(cat) {
			cat = ""
		}

		cats := make([]guideCategory, 0, len(guideCategoryOrder))
		for _, k := range guideCategoryOrder {
			lblKey := "guides.cat.all"
			if k != "" {
				lblKey = "guides.cat." + k
			}
			cats = append(cats, guideCategory{
				Key:    k,
				Label:  p.mtr(lblKey),
				Active: k == cat,
			})
		}

		allCards := AllGuideCards(lang, cat)
		var featured []guideCard
		cards := allCards
		if cat == "" {
			featured = FeaturedGuides(lang, 3)
			if len(featured) > 0 {
				featuredSlugs := make(map[string]bool, len(featured))
				for _, fc := range featured {
					featuredSlugs[fc.Slug] = true
				}
				filtered := make([]guideCard, 0, len(allCards))
				for _, c := range allCards {
					if !featuredSlugs[c.Slug] {
						filtered = append(filtered, c)
					}
				}
				cards = filtered
			}
		}

		itemList := make([]any, 0, len(allCards))
		for i, c := range allCards {
			itemList = append(itemList, map[string]any{
				"@type":    "ListItem",
				"position": i + 1,
				"name":     c.Title,
				"url":      cfg.PublicBase + "/pruvodce/" + c.Slug + "?lang=" + lang,
			})
		}
		collection := pyJSON(map[string]any{
			"@context":    "https://schema.org",
			"@type":       "CollectionPage",
			"name":        p.mtr("guides.h1"),
			"description": p.mtr("guides.meta_description"),
			"url":         p.canonical,
			"inLanguage":  lang,
			"mainEntity": map[string]any{
				"@type":           "ItemList",
				"itemListElement": itemList,
			},
		})
		bc := breadcrumbJSON(cfg.PublicBase, [][2]string{
			{"UbyHost", "/?lang=" + lang},
			{p.mtr("header.guides"), "/pruvodce?lang=" + lang},
		})

		data := guidesHubData{
			pg:             p,
			ActiveCategory: cat,
			Categories:     cats,
			FeaturedCards:  featured,
			Cards:          cards,
			JSONBlocks:     []jsonBlock{{ExtraJSON: collection}, {ExtraJSON: bc}},
		}
		var buf bytes.Buffer
		if err := guidesHubTmpl.ExecuteTemplate(&buf, "guides_hub.tmpl", data); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		pageFinish(w, r, cfg, buf.Bytes())
	}
}

// --- Rich Guide (/pruvodce/{slug}) ---

type richGuideData struct {
	*pg
	RichGuide    richGuide
	RichLocale   richGuideLocale
	ReadMins     string
	CategoryLbl  string
	RelatedCards []guideCard
	JSONBlocks   []jsonBlock
}

// RichGuideHandler serves GET /pruvodce/{slug} from the embedded rich guide engine.
func RichGuideHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig(d.Getenv)
		slug := r.PathValue("slug")
		guideLang := routeLang(r)
		if guideLang != "cs" {
			guideLang = "en"
		}
		rg, loc, ok := LookupRichGuide(slug, guideLang)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				_, _ = io.WriteString(w, `{"detail":"Not Found"}`)
			}
			return
		}

		path := "/pruvodce/" + slug
		lang := resolveLang(r, d.SignedIn)
		p := newPG(path, lang, cfg)
		p.Slug = slug
		p.Active, p.SwitchPath = "guides", path
		p.headLinks(r)
		p.SignupHref = resolveSignupHref(cfg, d.Getenv, guideLang, r.URL.Query(), "guides", slug)

		officialURL := loc.OfficialURL
		if officialURL == "" {
			officialURL = p.OfficialLink()
		}

		legacySections := make([]guideSection, 0, len(loc.Sections))
		for _, s := range loc.Sections {
			legacySections = append(legacySections, guideSection{
				Heading:    s.Heading,
				Paragraphs: s.Paragraphs,
			})
		}
		p.Guide = guideData{
			Title:       loc.Title,
			Updated:     rg.Updated,
			Description: loc.Description,
			Eyebrow:     loc.Eyebrow,
			Lede:        loc.Lede,
			OfficialURL: officialURL,
			Sections:    legacySections,
			Checklist:   loc.Checklist,
		}

		related := relatedGuideCards(rg, guideLang, 3)
		for _, rc := range related {
			p.Guides = append(p.Guides, guideEntry{Slug: rc.Slug, Title: rc.Title})
		}

		bc := breadcrumbJSON(cfg.PublicBase, [][2]string{
			{"UbyHost", "/?lang=" + lang},
			{p.mtr("header.guides"), "/pruvodce?lang=" + lang},
			{loc.Title, path + "?lang=" + lang},
		})
		blocks := []jsonBlock{{ExtraJSON: bc}}
		if len(loc.FAQs) > 0 {
			blocks = append(blocks, jsonBlock{ExtraJSON: faqSchemaJSON(loc.FAQs)})
		}

		catLbl := mtrLang(lang, "guides.cat."+rg.Category)
		if catLbl == "guides.cat."+rg.Category {
			catLbl = rg.Category
		}

		data := richGuideData{
			pg:           p,
			RichGuide:    rg,
			RichLocale:   loc,
			ReadMins:     strconv.Itoa(rg.ReadingMinutes),
			CategoryLbl:  catLbl,
			RelatedCards: related,
			JSONBlocks:   blocks,
		}
		var buf bytes.Buffer
		if err := pageSets["guide"].ExecuteTemplate(&buf, "guide.tmpl", data); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		pageFinish(w, r, cfg, buf.Bytes())
	}
}

// --- Commercial BOFU pages (/airbnb-ubyport, /booking-ubyport, /srovnani) ---

type commercialStep struct {
	Num   string
	Title string
	Body  string
}

type commercialRow struct {
	Label string
	ColA  string
	ColB  string
	ColC  string
}

type commercialData struct {
	*pg
	PageTitle     string
	MetaDesc      string
	Eyebrow       string
	H1            string
	Lede          string
	CTASecondary  string
	StepsEyebrow  string
	StepsTitle    string
	Steps         []commercialStep
	TableEyebrow  string
	TableTitle    string
	TableLede     string
	ColFeature    string
	ColA          string
	ColB          string
	ColC          string
	HasColC       bool
	TableRows     []commercialRow
	FAQEyebrow    string
	FAQTitle      string
	FAQs          []guideFAQ
	CTATitle      string
	CTABody       string
	RelatedGuides []guideCard
	JSONBlocks    []jsonBlock
}

type commercialSpec struct {
	path     string
	prefix   string
	campaign string
	hasColC  bool
}

var commercialSpecs = map[string]commercialSpec{
	"airbnb-ubyport":  {path: "/airbnb-ubyport", prefix: "comm.airbnb", campaign: "airbnb_ubyport", hasColC: false},
	"airbnb":          {path: "/airbnb-ubyport", prefix: "comm.airbnb", campaign: "airbnb_ubyport", hasColC: false},
	"booking-ubyport": {path: "/booking-ubyport", prefix: "comm.booking", campaign: "booking_ubyport", hasColC: false},
	"booking":         {path: "/booking-ubyport", prefix: "comm.booking", campaign: "booking_ubyport", hasColC: false},
	"srovnani":        {path: "/srovnani", prefix: "comm.compare", campaign: "compare", hasColC: true},
	"compare":         {path: "/srovnani", prefix: "comm.compare", campaign: "compare", hasColC: true},
}

// CommercialHandler serves GET /airbnb-ubyport, GET /booking-ubyport, and GET /srovnani.
func CommercialHandler(slug string, d Deps) http.HandlerFunc {
	spec, ok := commercialSpecs[slug]
	if !ok {
		panic("public: unknown commercial page slug: " + slug)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig(d.Getenv)
		lang := resolveLang(r, d.SignedIn)
		p := newPG(spec.path, lang, cfg)
		p.Active, p.SwitchPath = "", spec.path
		p.headLinks(r)
		p.SignupHref = resolveSignupHref(cfg, d.Getenv, routeLang(r), r.URL.Query(), "landing", spec.campaign)

		pre := spec.prefix + "."
		steps := make([]commercialStep, 0, 4)
		for i := 1; i <= 4; i++ {
			id := strconv.Itoa(i)
			steps = append(steps, commercialStep{
				Num:   "0" + id,
				Title: p.mtr(pre + "steps." + id + ".title"),
				Body:  p.mtr(pre + "steps." + id + ".body"),
			})
		}

		rows := make([]commercialRow, 0, 6)
		for i := 1; i <= 6; i++ {
			id := strconv.Itoa(i)
			row := commercialRow{
				Label: p.mtr(pre + "table.row." + id + ".label"),
				ColA:  p.mtr(pre + "table.row." + id + ".a"),
				ColB:  p.mtr(pre + "table.row." + id + ".b"),
			}
			if spec.hasColC {
				row.ColC = p.mtr(pre + "table.row." + id + ".c")
			}
			rows = append(rows, row)
		}

		faqs := make([]guideFAQ, 0, 4)
		for i := 1; i <= 4; i++ {
			id := strconv.Itoa(i)
			faqs = append(faqs, guideFAQ{
				Q: p.mtr(pre + "faq." + id + ".q"),
				A: p.mtr(pre + "faq." + id + ".a"),
			})
		}

		webPage := pyJSON(map[string]any{
			"@context":    "https://schema.org",
			"@type":       "WebPage",
			"name":        p.mtr(pre + "page_title"),
			"description": p.mtr(pre + "meta_description"),
			"url":         p.canonical,
			"inLanguage":  lang,
			"isPartOf":    map[string]any{"@type": "WebSite", "name": "UbyHost", "url": cfg.PublicBase + "/"},
		})
		bc := breadcrumbJSON(cfg.PublicBase, [][2]string{
			{"UbyHost", "/?lang=" + lang},
			{p.mtr(pre + "h1"), spec.path + "?lang=" + lang},
		})

		data := commercialData{
			pg:            p,
			PageTitle:     p.mtr(pre + "page_title"),
			MetaDesc:      p.mtr(pre + "meta_description"),
			Eyebrow:       p.mtr(pre + "eyebrow"),
			H1:            p.mtr(pre + "h1"),
			Lede:          p.mtr(pre + "lede"),
			CTASecondary:  p.mtr(pre + "cta_secondary"),
			StepsEyebrow:  p.mtr(pre + "steps.eyebrow"),
			StepsTitle:    p.mtr(pre + "steps.title"),
			Steps:         steps,
			TableEyebrow:  p.mtr(pre + "table.eyebrow"),
			TableTitle:    p.mtr(pre + "table.title"),
			TableLede:     p.mtr(pre + "table.lede"),
			ColFeature:    p.mtr(pre + "table.col.feature"),
			ColA:          p.mtr(pre + "table.col.a"),
			ColB:          p.mtr(pre + "table.col.b"),
			HasColC:       spec.hasColC,
			TableRows:     rows,
			FAQEyebrow:    p.mtr(pre + "faq.eyebrow"),
			FAQTitle:      p.mtr(pre + "faq.title"),
			FAQs:          faqs,
			CTATitle:      p.mtr(pre + "cta.title"),
			CTABody:       p.mtr(pre + "cta.body"),
			RelatedGuides: FeaturedGuides(lang, 3),
			JSONBlocks: []jsonBlock{
				{ExtraJSON: webPage},
				{ExtraJSON: faqSchemaJSON(faqs)},
				{ExtraJSON: bc},
			},
		}
		if spec.hasColC {
			data.ColC = p.mtr(pre + "table.col.c")
		}

		var buf bytes.Buffer
		if err := commercialTmpl.ExecuteTemplate(&buf, "commercial.tmpl", data); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		pageFinish(w, r, cfg, buf.Bytes())
	}
}

// --- Free Deadline Calculator (/nastroje/kalkulacka-lhuty-ubyport) ---

var csWeekdays = []string{"neděle", "pondělí", "úterý", "středa", "čtvrtek", "pátek", "sobota"}
var enWeekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

func formatDateWithWeekday(day time.Time, lang string) string {
	if lang == "en" {
		return fmt.Sprintf("%s, %d %s %d", enWeekdays[day.Weekday()], day.Day(), enMonths[day.Month()-1], day.Year())
	}
	return fmt.Sprintf("%s %d. %s %d", csWeekdays[day.Weekday()], day.Day(), csMonths[day.Month()-1], day.Year())
}

type scheduleRow struct {
	CheckInLabel  string
	DeadlineLabel string
	Note          string
	Selected      bool
	Weekend       bool
}

type deadlineToolData struct {
	*pg
	CheckInISO    string
	CheckInLabel  string
	DeadlineISO   string
	DeadlineLabel string
	IsWeekend     bool
	ResultNote    string
	ScheduleRows  []scheduleRow
	FAQs          []guideFAQ
	RelatedGuides []guideCard
	JSONBlocks    []jsonBlock
}

// DeadlineToolHandler serves GET /nastroje/kalkulacka-lhuty-ubyport.
func DeadlineToolHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig(d.Getenv)
		lang := resolveLang(r, d.SignedIn)
		const path = "/nastroje/kalkulacka-lhuty-ubyport"
		p := newPG(path, lang, cfg)
		p.Active, p.SwitchPath = "tools", path
		p.headLinks(r)
		p.SignupHref = resolveSignupHref(cfg, d.Getenv, routeLang(r), r.URL.Query(), "tool", "deadline_calculator")

		nowLocal := deadlines.LocalNow(nowFunc())
		checkIn := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.UTC)
		if raw := strings.TrimSpace(r.URL.Query().Get("checkin")); raw != "" {
			if parsed, err := time.Parse("2006-01-02", raw); err == nil {
				checkIn = time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC)
			}
		}

		deadline := deadlines.ReportingDeadline(checkIn)
		isWeekend := !deadlines.IsWorkingDay(checkIn)
		checkInISO := checkIn.Format("2006-01-02")
		deadlineISO := deadline.Format("2006-01-02")

		resultNote := p.mtr("tool.result.workday_note")
		if isWeekend {
			resultNote = p.mtr("tool.result.weekend_note")
		}

		// Mon..Sun schedule for the week containing checkIn.
		offset := (int(checkIn.Weekday()) + 6) % 7
		monday := checkIn.AddDate(0, 0, -offset)
		schedule := make([]scheduleRow, 0, 7)
		for i := 0; i < 7; i++ {
			day := monday.AddDate(0, 0, i)
			dl := deadlines.ReportingDeadline(day)
			wk := !deadlines.IsWorkingDay(day)
			note := p.mtr("tool.schedule.note.workday")
			if wk {
				note = p.mtr("tool.schedule.note.weekend")
			}
			schedule = append(schedule, scheduleRow{
				CheckInLabel:  formatDateWithWeekday(day, lang),
				DeadlineLabel: formatDateWithWeekday(dl, lang),
				Note:          note,
				Selected:      day.Format("2006-01-02") == checkInISO,
				Weekend:       wk,
			})
		}

		faqs := make([]guideFAQ, 0, 4)
		for i := 1; i <= 4; i++ {
			id := strconv.Itoa(i)
			faqs = append(faqs, guideFAQ{
				Q: p.mtr("tool.faq." + id + ".q"),
				A: p.mtr("tool.faq." + id + ".a"),
			})
		}

		webApp := pyJSON(map[string]any{
			"@context":            "https://schema.org",
			"@type":               "WebApplication",
			"name":                p.mtr("tool.h1"),
			"description":         p.mtr("tool.meta_description"),
			"url":                 p.canonical,
			"applicationCategory": "UtilitiesApplication",
			"operatingSystem":     "Web",
			"inLanguage":          lang,
			"offers": map[string]any{
				"@type":         "Offer",
				"price":         "0",
				"priceCurrency": "CZK",
			},
		})
		bc := breadcrumbJSON(cfg.PublicBase, [][2]string{
			{"UbyHost", "/?lang=" + lang},
			{p.mtr("tool.h1"), path + "?lang=" + lang},
		})

		data := deadlineToolData{
			pg:            p,
			CheckInISO:    checkInISO,
			CheckInLabel:  formatDateWithWeekday(checkIn, lang),
			DeadlineISO:   deadlineISO,
			DeadlineLabel: formatDateWithWeekday(deadline, lang),
			IsWeekend:     isWeekend,
			ResultNote:    resultNote,
			ScheduleRows:  schedule,
			FAQs:          faqs,
			RelatedGuides: FeaturedGuides(lang, 3),
			JSONBlocks: []jsonBlock{
				{ExtraJSON: webApp},
				{ExtraJSON: faqSchemaJSON(faqs)},
				{ExtraJSON: bc},
			},
		}

		var buf bytes.Buffer
		if err := deadlineToolTmpl.ExecuteTemplate(&buf, "deadline_tool.tmpl", data); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		pageFinish(w, r, cfg, buf.Bytes())
	}
}
