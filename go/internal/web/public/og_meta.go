package public

// Open Graph image, header CTA, structured data JSON-LD, and featured guide
// helpers on *pg for the marketing and SEO pages.

// OGImage returns the absolute escaped Open Graph preview image URL.
func (p *pg) OGImage() string {
	return esc(p.cfg.PublicBase + "/static/og-ubyhost.png?v=20261201-seo1")
}

// HeaderCTAHref returns the escaped sign-up link when sign-up is enabled,
// otherwise the language-aware login link.
func (p *pg) HeaderCTAHref() string {
	if p.SignupHref != "" {
		return esc(p.SignupHref)
	}
	return "/login?lang=" + p.Lang
}

// HeaderCTAEvent returns the cookieless analytics event name for the header CTA.
func (p *pg) HeaderCTAEvent() string {
	if p.SignupHref != "" {
		return "signup_start"
	}
	return "login_click"
}

func (p *pg) websiteSchema() map[string]any {
	return map[string]any{
		"@type":      "WebSite",
		"name":       "UbyHost",
		"url":        p.cfg.PublicBase + "/",
		"inLanguage": p.Lang,
	}
}

func (p *pg) orgSchema() map[string]any {
	return map[string]any{
		"@type": "Organization",
		"name":  "UbyHost",
		"url":   p.cfg.PublicBase + "/",
		"logo":  p.cfg.PublicBase + "/static/ubyhost-logo.png?v=20261125-logo",
		"email": p.cfg.OpEmail,
	}
}

func (p *pg) appSchema() map[string]any {
	desc := p.mtr("home.cap.lede")
	return map[string]any{
		"@type":               "SoftwareApplication",
		"name":                "UbyHost",
		"applicationCategory": "BusinessApplication",
		"operatingSystem":     "Web",
		"url":                 p.cfg.PublicBase + "/",
		"description":         desc,
		"inLanguage":          []any{"cs", "en"},
		"offers": map[string]any{
			"@type":         "Offer",
			"price":         "99",
			"priceCurrency": "CZK",
			"url":           p.cfg.PublicBase + "/cenik?lang=" + p.Lang,
		},
	}
}

// WebSiteJSON renders the standalone WebSite JSON-LD block.
func (p *pg) WebSiteJSON() string {
	m := p.websiteSchema()
	m["@context"] = "https://schema.org"
	return pyJSON(m)
}

// OrgJSON renders the standalone Organization JSON-LD block.
func (p *pg) OrgJSON() string {
	m := p.orgSchema()
	m["@context"] = "https://schema.org"
	return pyJSON(m)
}

// AppJSON renders the standalone SoftwareApplication JSON-LD block.
func (p *pg) AppJSON() string {
	m := p.appSchema()
	m["@context"] = "https://schema.org"
	return pyJSON(m)
}

// LandingJSON renders the combined WebSite + Organization + SoftwareApplication
// JSON-LD graph for the homepage.
func (p *pg) LandingJSON() string {
	return pyJSON(map[string]any{
		"@context": "https://schema.org",
		"@graph": []any{
			p.websiteSchema(),
			p.orgSchema(),
			p.appSchema(),
		},
	})
}

// FeaturedGuides returns up to 3 featured guides for the current page language.
func (p *pg) FeaturedGuides() []guideCard {
	return FeaturedGuides(p.Lang, 3)
}
