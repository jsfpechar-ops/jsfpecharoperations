package public

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

var stayFeeToolTmpl = parseMarketingTemplate("stay_fee_tool")

type stayFeeCity struct {
	Key      string
	NameCS   string
	NameEN   string
	Rate     int
	NoteCS   string
	NoteEN   string
	DecreeCS string
	DecreeEN string
}

var stayFeeCities = []stayFeeCity{
	{
		Key:      "praha",
		NameCS:   "Praha",
		NameEN:   "Prague",
		Rate:     50,
		NoteCS:   "Airbnb vybírá poplatek za hostitele v rámci dohody s městem, evidenční kniha a ohlášení ale zůstávají na hostiteli.",
		NoteEN:   "Airbnb collects the fee under its city agreement, but hosts still keep the register and file municipal declarations.",
		DecreeCS: "OZV hl. m. Prahy č. 18/2019 Sb. hl. m. Prahy",
		DecreeEN: "Prague Municipal Decree No. 18/2019",
	},
	{
		Key:      "brno",
		NameCS:   "Brno",
		NameEN:   "Brno",
		Rate:     40,
		NoteCS:   "Hostitel vybírá a odvádí poplatek městu sám za všechny rezervace včetně Airbnb a Booking.com.",
		NoteEN:   "Hosts collect and remit the fee directly for all bookings, including Airbnb and Booking.com.",
		DecreeCS: "OZV statutárního města Brna č. 21/2023",
		DecreeEN: "Brno Municipal Decree No. 21/2023",
	},
	{
		Key:      "krumlov",
		NameCS:   "Český Krumlov",
		NameEN:   "Český Krumlov",
		Rate:     50,
		NoteCS:   "Horní zákonná sazba 50 Kč za osobu a noc; ověřte aktuální termín odvodu na webu města.",
		NoteEN:   "Maximum statutory rate of 50 CZK per person per night; verify current remittance deadlines with the city.",
		DecreeCS: "OZV města Český Krumlov o místním poplatku z pobytu",
		DecreeEN: "Český Krumlov Municipal Stay Fee Decree",
	},
	{
		Key:      "kv",
		NameCS:   "Karlovy Vary",
		NameEN:   "Karlovy Vary",
		Rate:     50,
		NoteCS:   "Lázeňské město s maximální sazbou 50 Kč; pro lázeňskou léčebně rehabilitační péči platí zákonné osvobození.",
		NoteEN:   "Spa city at the 50 CZK cap; statutory exemptions apply to reimbursed medical spa stays.",
		DecreeCS: "OZV statutárního města Karlovy Vary",
		DecreeEN: "Karlovy Vary Municipal Stay Fee Decree",
	},
	{
		Key:      "spindl",
		NameCS:   "Špindlerův Mlýn",
		NameEN:   "Špindlerův Mlýn",
		Rate:     50,
		NoteCS:   "Celoroční sazba 50 Kč za osobu a noc; evidence pobytů se uchovává 6 let.",
		NoteEN:   "Year-round rate of 50 CZK per person per night; stay fee records must be kept for 6 years.",
		DecreeCS: "OZV města Špindlerův Mlýn",
		DecreeEN: "Špindlerův Mlýn Municipal Stay Fee Decree",
	},
}

type stayFeeCityOption struct {
	Value    string
	Label    string
	Selected bool
}

type stayFeePresetRow struct {
	City     string
	RateText string
	Note     string
	Selected bool
}

type stayFeeCopy struct {
	PageTitle        string
	MetaDescription  string
	BreadcrumbTools  string
	BreadcrumbSelf   string
	Eyebrow          string
	H1               string
	Lede             string
	CityLabel        string
	CityHint         string
	CustomRateLabel  string
	CustomRateHint   string
	NightsLabel      string
	NightsHint       string
	AdultsLabel      string
	AdultsHint       string
	ExemptLabel      string
	ExemptHint       string
	SubmitLabel      string
	ResultEyebrow    string
	ResultTotalLabel string
	ResultBreakLabel string
	ResultCityLabel  string
	ResultDaysLabel  string
	LawTitle         string
	LawBody          string
	LawAirbnbNote    string
	RatesEyebrow     string
	RatesTitle       string
	RatesColCity     string
	RatesColRate     string
	RatesColNote     string
	RatesFootnote    string
	CTAEyebrow       string
	CTATitle         string
	CTABody          string
	DeadlineToolLink string
	FAQEyebrow       string
	FAQTitle         string
	GuidesEyebrow    string
	GuidesTitle      string
}

type stayFeeToolData struct {
	*pg
	Copy            stayFeeCopy
	CityOptions     []stayFeeCityOption
	CustomRateValue string
	NightsValue     string
	AdultsValue     string
	ExemptValue     string
	SelectedCityLbl string
	TotalFormatted  string
	BreakdownText   string
	BillableDaysLbl string
	ExemptNote      string
	CapNote         string
	CappedAt60      bool
	PresetRows      []stayFeePresetRow
	FAQs            []guideFAQ
	RelatedGuides   []guideCard
	JSONBlocks      []jsonBlock
}

func stayFeeCopyFor(lang string) stayFeeCopy {
	if lang == "en" {
		return stayFeeCopy{
			PageTitle:        "Czech Stay Fee Calculator (Prague, Brno & Custom Rate) | UbyHost",
			MetaDescription:  "Calculate the Czech municipal stay fee for Prague, Brno, or any custom rate under Act No. 565/1990 Coll., including the 60-night cap and exemptions.",
			BreadcrumbTools:  "Tools",
			BreadcrumbSelf:   "Stay fee calculator",
			Eyebrow:          "Free tool for Czech hosts",
			H1:               "Czech Stay Fee Calculator (poplatek z pobytu)",
			Lede:             "Calculate the exact municipal stay fee under Act No. 565/1990 Coll. for Prague, Brno, spa towns, or any custom municipal rate up to 50 CZK per person per night.",
			CityLabel:        "Municipality / rate",
			CityHint:         "Pick a preset Czech city or choose Custom rate to enter any municipal rate.",
			CustomRateLabel:  "Custom rate (CZK / person / night)",
			CustomRateHint:   "Optional override (0 to 50 CZK). Leave blank to use the selected municipality rate.",
			NightsLabel:      "Number of nights",
			NightsHint:       "Stays longer than 60 consecutive paid days are capped at 60 billable nights by law.",
			AdultsLabel:      "Paying adult guests (18+)",
			AdultsHint:       "Guests aged 18 and older who are not exempt under Section 3b.",
			ExemptLabel:      "Exempt guests (children under 18, ZTP/P)",
			ExemptHint:       "Exempt guests pay 0 CZK but must still be recorded in the stay fee register.",
			SubmitLabel:      "Calculate stay fee",
			ResultEyebrow:    "Calculated stay fee",
			ResultTotalLabel: "Total stay fee due",
			ResultBreakLabel: "Calculation breakdown",
			ResultCityLabel:  "Applied municipality & rate",
			ResultDaysLabel:  "Billable nights",
			LawTitle:         "How the Czech stay fee works (Act No. 565/1990 Coll., Sec. 3a-3d)",
			LawBody:          "Under Act No. 565/1990 Coll. on Local Fees (Sections 3a to 3d), municipalities may levy a stay fee up to 50 CZK per person for each commenced day of stay, excluding the day of arrival, for stays of up to 60 consecutive calendar days with the same accommodation provider. Minors under 18, ZTP/P disability card holders and their guide, blind or dependent persons, and other groups listed in Section 3b are exempt.",
			LawAirbnbNote:    "Airbnb vs. Booking.com note: even when Airbnb collects and remits the stay fee in Prague under its municipal agreement, hosts must still maintain the statutory 6-year stay fee register (evidenční kniha) and submit periodic municipal declarations. On Booking.com and direct bookings, hosts collect and remit the stay fee themselves.",
			RatesEyebrow:     "Popular Czech destinations",
			RatesTitle:       "Reference municipal stay fee rates",
			RatesColCity:     "Municipality",
			RatesColRate:     "Rate / person / night",
			RatesColNote:     "Collection & compliance note",
			RatesFootnote:    "Municipal rates are set by local generally binding decrees (obecně závazná vyhláška). Always verify the current decree published by your municipality.",
			CTAEyebrow:       "Automated stay fee ledger",
			CTATitle:         "Stop calculating stay fees in spreadsheets",
			CTABody:          "UbyHost calculates the stay fee automatically for every reservation, tracks exempt guests, keeps your 6-year evidenční kniha ready for audit, and submits foreign guests to UbyPort.",
			DeadlineToolLink: "UbyPort deadline calculator",
			FAQEyebrow:       "Frequently asked questions",
			FAQTitle:         "Czech stay fee rules in practice",
			GuidesEyebrow:    "Related guides",
			GuidesTitle:      "Stay fee and guestbook guides",
		}
	}
	return stayFeeCopy{
		PageTitle:        "Kalkulačka poplatku z pobytu (Praha, Brno i vlastní sazba) | UbyHost",
		MetaDescription:  "Spočítejte poplatek z pobytu pro Prahu, Brno i vlastní obec podle zákona č. 565/1990 Sb. Včetně limitu 60 nocí a osvobození dětí do 18 let.",
		BreadcrumbTools:  "Nástroje",
		BreadcrumbSelf:   "Kalkulačka poplatku z pobytu",
		Eyebrow:          "Bezplatný nástroj pro ubytovatele",
		H1:               "Kalkulačka poplatku z pobytu",
		Lede:             "Spočítejte si přesný místní poplatek z pobytu podle zákona č. 565/1990 Sb. pro Prahu, Brno, lázeňská města nebo vlastní sazbu obce až do 50 Kč za osobu a noc.",
		CityLabel:        "Obec / sazba",
		CityHint:         "Vyberte obec z předvolby nebo zvolte Vlastní sazbu pro libovolnou obec v ČR.",
		CustomRateLabel:  "Vlastní sazba (Kč / osoba / noc)",
		CustomRateHint:   "Volitelné přepsání sazby (0 až 50 Kč). Nechte prázdné pro použití sazby vybrané obce.",
		NightsLabel:      "Počet nocí",
		NightsHint:       "Poplatek se podle zákona vybírá nejvýše za 60 po sobě jdoucích kalendářních dnů pobytu.",
		AdultsLabel:      "Platící dospělí hosté (18+)",
		AdultsHint:       "Hosté starší 18 let, na které se nevztahuje osvobození podle § 3b.",
		ExemptLabel:      "Osvobození hosté (děti do 18 let, ZTP/P)",
		ExemptHint:       "Osvobození hosté platí 0 Kč, ale důvod osvobození patří do evidenční knihy.",
		SubmitLabel:      "Spočítat poplatek z pobytu",
		ResultEyebrow:    "Výsledek výpočtu",
		ResultTotalLabel: "Celkový poplatek z pobytu",
		ResultBreakLabel: "Rozpis výpočtu",
		ResultCityLabel:  "Použitá obec a sazba",
		ResultDaysLabel:  "Zpoplatněné noci",
		LawTitle:         "Jak funguje poplatek z pobytu (zákon č. 565/1990 Sb., § 3a-3d)",
		LawBody:          "Podle zákona č. 565/1990 Sb., o místních poplatcích (§ 3a až 3d), může obec stanovit poplatek z pobytu až 50 Kč za osobu a každý započatý den pobytu, s výjimkou dne jeho počátku, nejvýše však za 60 po sobě jdoucích kalendářních dnů u jednoho poskytovatele ubytování. Od poplatku jsou podle § 3b osvobozeny osoby mladší 18 let, držitelé průkazu ZTP/P a jejich průvodci, osoby nevidomé nebo závislé na pomoci jiné fyzické osoby a další zákonem vymezené skupiny.",
		LawAirbnbNote:    "Airbnb vs. Booking.com: i když Airbnb v Praze poplatek vybírá a odvádí za hostitele na základě dohody s městem, hostitel má stále povinnost vést evidenční knihu po dobu 6 let a podávat obci pravidelná ohlášení. U rezervací z Booking.com a přímých rezervací vybírá a odvádí poplatek sám ubytovatel.",
		RatesEyebrow:     "Časté destinace v ČR",
		RatesTitle:       "Přehled orientačních sazeb poplatku z pobytu",
		RatesColCity:     "Obec",
		RatesColRate:     "Sazba / osoba / noc",
		RatesColNote:     "Poznámka k výběru a evidenci",
		RatesFootnote:    "Konkrétní sazbu a termíny odvodu stanovuje obecně závazná vyhláška dané obce. Před podáním ohlášení si vždy ověřte aktuální znění vyhlášky vaší obce.",
		CTAEyebrow:       "Automatická evidence poplatků",
		CTATitle:         "Přestaňte počítat poplatek z pobytu ručně v tabulkách",
		CTABody:          "UbyHost automaticky spočítá poplatek z pobytu pro každou rezervaci, pohlídá osvobozené hosty, vede evidenční knihu na 6 let a odešle cizince na UbyPort.",
		DeadlineToolLink: "Kalkulačka lhůty UbyPort",
		FAQEyebrow:       "Časté dotazy",
		FAQTitle:         "Poplatek z pobytu v praxi ubytovatele",
		GuidesEyebrow:    "Související průvodci",
		GuidesTitle:      "Průvodci k poplatku z pobytu a evidenční knize",
	}
}

func stayFeeFAQsFor(lang string) []guideFAQ {
	if lang == "en" {
		return []guideFAQ{
			{
				Q: "Who is exempt from the Czech municipal stay fee?",
				A: "Under Section 3b of Act No. 565/1990 Coll., persons under 18 years of age, ZTP/P disability card holders and their guides, blind or dependent persons, hospitalized patients, and certain seasonal or care workers are exempt. You must still record exempt guests and the reason for exemption in your stay fee register.",
			},
			{
				Q: "How does the 60-night statutory cap work?",
				A: "The stay fee applies only to stays of at most 60 consecutive calendar days with the same accommodation provider. If a guest stays longer than 60 nights under a single continuous stay, only the first 60 nights are subject to the fee.",
			},
			{
				Q: "If Airbnb collects the stay fee in Prague, do I still need a stay fee register?",
				A: "Yes. Airbnb's agreement with Prague covers collection and remittance for Airbnb bookings, but it does not remove the host's statutory duty to keep the evidenční kniha for 6 years and submit municipal declarations according to the Prague decree.",
			},
			{
				Q: "What is the maximum legal stay fee rate in the Czech Republic?",
				A: "Act No. 565/1990 Coll. sets a statutory ceiling of 50 CZK per person per night. Each municipality decides by local decree whether to charge the fee and at what rate up to 50 CZK.",
			},
		}
	}
	return []guideFAQ{
		{
			Q: "Kdo je osvobozen od poplatku z pobytu?",
			A: "Podle § 3b zákona č. 565/1990 Sb. neplatí poplatek osoby mladší 18 let, držitelé průkazu ZTP/P a jejich průvodci, osoby nevidomé nebo závislé na pomoci jiné fyzické osoby, hospitalizovaní pacienti a další zákonem vymezené skupiny. Osvobozené hosty a důvod osvobození ale musíte uvést v evidenční knize.",
		},
		{
			Q: "Jak funguje zákonný limit 60 nocí?",
			A: "Předmětem poplatku je pouze pobyt v délce nejvýše 60 po sobě jdoucích kalendářních dnů u jednoho poskytovatele ubytování. Pokud host zůstane déle než 60 nocí v kuse, poplatek se počítá maximálně za 60 nocí.",
		},
		{
			Q: "Musím v Praze vést evidenční knihu, když poplatek vybírá Airbnb?",
			A: "Ano. Dohoda mezi Airbnb a Prahou řeší výběr a odvod poplatku z rezervací přes Airbnb, ale nezbavuje ubytovatele povinnosti vést evidenční knihu po dobu 6 let ani podávat městské části pravidelná ohlášení.",
		},
		{
			Q: "Jaká je nejvyšší možná sazba poplatku z pobytu v ČR?",
			A: "Zákon č. 565/1990 Sb. stanovuje horní hranici 50 Kč za osobu a každý započatý den pobytu. Konkrétní výši sazby (0 až 50 Kč) si každá obec určuje vlastní obecně závaznou vyhláškou.",
		},
	}
}

func parseBoundedInt(raw string, minVal, maxVal, fallback int) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, false
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback, false
	}
	if v < minVal {
		return minVal, true
	}
	if v > maxVal {
		return maxVal, true
	}
	return v, true
}

func formatCurrencyCZK(amount int, lang string) string {
	if lang == "en" {
		return kc(amount, "en") + " CZK"
	}
	return kc(amount, "cs") + "\u00a0Kč"
}

func formatBreakdown(adults, billableNights, rate int, lang string) string {
	if lang == "en" {
		gWord := "guests"
		if adults == 1 {
			gWord = "guest"
		}
		nWord := "nights"
		if billableNights == 1 {
			nWord = "night"
		}
		return fmt.Sprintf("%d %s × %d %s × %s", adults, gWord, billableNights, nWord, formatCurrencyCZK(rate, lang))
	}
	gWord := "hostů"
	if adults == 1 {
		gWord = "host"
	} else if adults >= 2 && adults <= 4 {
		gWord = "hosté"
	}
	nWord := "nocí"
	if billableNights == 1 {
		nWord = "noc"
	} else if billableNights >= 2 && billableNights <= 4 {
		nWord = "noci"
	}
	return fmt.Sprintf("%d %s × %d %s × %s", adults, gWord, billableNights, nWord, formatCurrencyCZK(rate, lang))
}

func stayFeeRelatedGuides(lang string) []guideCard {
	slugs := []string{
		"poplatek-z-pobytu-praha",
		"poplatek-z-pobytu-brno-a-mesta",
		"online-ubytovaci-kniha",
	}
	out := make([]guideCard, 0, len(slugs))
	for _, slug := range slugs {
		if g, ok := richGuidesByKey[slug]; ok {
			out = append(out, toGuideCard(g, lang))
		}
	}
	return out
}

// StayFeeToolHandler serves GET /nastroje/kalkulacka-poplatku-z-pobytu.
func StayFeeToolHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig(d.Getenv)
		lang := resolveLang(r, d.SignedIn)
		const path = "/nastroje/kalkulacka-poplatku-z-pobytu"
		p := newPG(path, lang, cfg)
		p.Active, p.SwitchPath = "tools", path
		p.headLinks(r)
		p.SignupHref = resolveSignupHref(cfg, d.Getenv, routeLang(r), r.URL.Query(), "tool", "stay_fee_calculator")

		q := r.URL.Query()
		cityKey := strings.ToLower(strings.TrimSpace(q.Get("city")))
		var selectedCity *stayFeeCity
		for i := range stayFeeCities {
			if stayFeeCities[i].Key == cityKey {
				selectedCity = &stayFeeCities[i]
				break
			}
		}
		if cityKey != "custom" && selectedCity == nil {
			cityKey = "praha"
			selectedCity = &stayFeeCities[0]
		}

		rate := 50
		if selectedCity != nil {
			rate = selectedCity.Rate
		}
		rawRate := strings.TrimSpace(q.Get("rate"))
		customRateValue := ""
		if cityKey == "custom" {
			parsedRate, ok := parseBoundedInt(rawRate, 0, 50, 50)
			rate = parsedRate
			if ok || rawRate != "" {
				customRateValue = strconv.Itoa(rate)
			} else {
				customRateValue = strconv.Itoa(rate)
			}
		} else if rawRate != "" {
			if v, err := strconv.Atoi(rawRate); err == nil && v >= 0 && v <= 50 {
				rate = v
				customRateValue = strconv.Itoa(v)
			}
		}

		nights, _ := parseBoundedInt(q.Get("nights"), 1, 365, 3)
		adults, _ := parseBoundedInt(q.Get("adults"), 1, 50, 2)
		exempt, _ := parseBoundedInt(q.Get("exempt"), 0, 50, 0)

		billableNights := nights
		cappedAt60 := nights > 60
		if cappedAt60 {
			billableNights = 60
		}
		totalCZK := rate * adults * billableNights

		cp := stayFeeCopyFor(lang)

		cityOpts := make([]stayFeeCityOption, 0, len(stayFeeCities)+1)
		presetRows := make([]stayFeePresetRow, 0, len(stayFeeCities))
		for _, c := range stayFeeCities {
			name := c.NameCS
			note := c.NoteCS
			if lang == "en" {
				name = c.NameEN
				note = c.NoteEN
			}
			cityOpts = append(cityOpts, stayFeeCityOption{
				Value:    c.Key,
				Label:    fmt.Sprintf("%s (%s)", name, formatCurrencyCZK(c.Rate, lang)),
				Selected: cityKey == c.Key,
			})
			presetRows = append(presetRows, stayFeePresetRow{
				City:     name,
				RateText: formatCurrencyCZK(c.Rate, lang),
				Note:     note,
				Selected: cityKey == c.Key && customRateValue == "",
			})
		}
		customLabel := "Vlastní sazba (0-50 Kč)"
		if lang == "en" {
			customLabel = "Custom rate (0-50 CZK)"
		}
		cityOpts = append(cityOpts, stayFeeCityOption{
			Value:    "custom",
			Label:    customLabel,
			Selected: cityKey == "custom",
		})

		selectedCityLbl := ""
		if cityKey == "custom" {
			if lang == "en" {
				selectedCityLbl = fmt.Sprintf("Custom rate (%s / night)", formatCurrencyCZK(rate, lang))
			} else {
				selectedCityLbl = fmt.Sprintf("Vlastní sazba (%s / noc)", formatCurrencyCZK(rate, lang))
			}
		} else if selectedCity != nil {
			name := selectedCity.NameCS
			if lang == "en" {
				name = selectedCity.NameEN
			}
			if customRateValue != "" && rate != selectedCity.Rate {
				if lang == "en" {
					selectedCityLbl = fmt.Sprintf("%s, custom override (%s / night)", name, formatCurrencyCZK(rate, lang))
				} else {
					selectedCityLbl = fmt.Sprintf("%s, vlastní sazba (%s / noc)", name, formatCurrencyCZK(rate, lang))
				}
			} else {
				if lang == "en" {
					selectedCityLbl = fmt.Sprintf("%s (%s / night)", name, formatCurrencyCZK(rate, lang))
				} else {
					selectedCityLbl = fmt.Sprintf("%s (%s / noc)", name, formatCurrencyCZK(rate, lang))
				}
			}
		}

		billableDaysLbl := strconv.Itoa(billableNights)
		if cappedAt60 {
			if lang == "en" {
				billableDaysLbl = fmt.Sprintf("60 of %d nights (statutory cap)", nights)
			} else {
				billableDaysLbl = fmt.Sprintf("60 z %d nocí (zákonný limit)", nights)
			}
		} else {
			if lang == "en" {
				if billableNights == 1 {
					billableDaysLbl = "1 night"
				} else {
					billableDaysLbl = fmt.Sprintf("%d nights", billableNights)
				}
			} else {
				if billableNights == 1 {
					billableDaysLbl = "1 noc"
				} else if billableNights >= 2 && billableNights <= 4 {
					billableDaysLbl = fmt.Sprintf("%d noci", billableNights)
				} else {
					billableDaysLbl = fmt.Sprintf("%d nocí", billableNights)
				}
			}
		}

		exemptNote := ""
		if exempt > 0 {
			if lang == "en" {
				if exempt == 1 {
					exemptNote = "1 exempt guest (child under 18 or ZTP/P holder) pays 0 CZK. Record the guest and exemption reason in your stay fee register."
				} else {
					exemptNote = fmt.Sprintf("%d exempt guests (children under 18 or ZTP/P holders) pay 0 CZK. Record each guest and exemption reason in your stay fee register.", exempt)
				}
			} else {
				if exempt == 1 {
					exemptNote = "1 osvobozený host (dítě do 18 let nebo držitel ZTP/P) platí 0 Kč. Host i důvod osvobození patří do evidenční knihy."
				} else if exempt >= 2 && exempt <= 4 {
					exemptNote = fmt.Sprintf("%d osvobození hosté (děti do 18 let nebo držitelé ZTP/P) platí 0 Kč. Hosté i důvod osvobození patří do evidenční knihy.", exempt)
				} else {
					exemptNote = fmt.Sprintf("%d osvobozených hostů (děti do 18 let nebo držitelé ZTP/P) platí 0 Kč. Hosté i důvod osvobození patří do evidenční knihy.", exempt)
				}
			}
		} else {
			if lang == "en" {
				exemptNote = "No exempt guests entered. Children under 18 and ZTP/P holders pay 0 CZK under Section 3b of Act No. 565/1990 Coll."
			} else {
				exemptNote = "Nezadali jste žádné osvobozené hosty. Děti do 18 let a držitelé průkazu ZTP/P platí podle § 3b zákona č. 565/1990 Sb. 0 Kč."
			}
		}

		capNote := ""
		if cappedAt60 {
			if lang == "en" {
				capNote = fmt.Sprintf("60-night statutory cap applied: you entered %d nights, so the fee is calculated for the maximum 60 consecutive paid days under Act No. 565/1990 Coll.", nights)
			} else {
				capNote = fmt.Sprintf("Uplatněn zákonný limit 60 nocí: zadali jste %d nocí, ale podle zákona č. 565/1990 Sb. se poplatek z pobytu počítá nejvýše za 60 po sobě jdoucích dnů.", nights)
			}
		}

		faqs := stayFeeFAQsFor(lang)
		webApp := pyJSON(map[string]any{
			"@context":            "https://schema.org",
			"@type":               "WebApplication",
			"name":                cp.H1,
			"description":         cp.MetaDescription,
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
			{cp.BreadcrumbSelf, path + "?lang=" + lang},
		})

		data := stayFeeToolData{
			pg:              p,
			Copy:            cp,
			CityOptions:     cityOpts,
			CustomRateValue: customRateValue,
			NightsValue:     strconv.Itoa(nights),
			AdultsValue:     strconv.Itoa(adults),
			ExemptValue:     strconv.Itoa(exempt),
			SelectedCityLbl: selectedCityLbl,
			TotalFormatted:  formatCurrencyCZK(totalCZK, lang),
			BreakdownText:   formatBreakdown(adults, billableNights, rate, lang),
			BillableDaysLbl: billableDaysLbl,
			ExemptNote:      exemptNote,
			CapNote:         capNote,
			CappedAt60:      cappedAt60,
			PresetRows:      presetRows,
			FAQs:            faqs,
			RelatedGuides:   stayFeeRelatedGuides(lang),
			JSONBlocks: []jsonBlock{
				{ExtraJSON: webApp},
				{ExtraJSON: faqSchemaJSON(faqs)},
				{ExtraJSON: bc},
			},
		}

		var buf bytes.Buffer
		if err := stayFeeToolTmpl.ExecuteTemplate(&buf, "stay_fee_tool.tmpl", data); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		pageFinish(w, r, cfg, buf.Bytes())
	}
}
