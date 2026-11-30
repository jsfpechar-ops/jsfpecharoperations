package mailnotify

var claimCatalogue = map[string]map[string]string{
	"en": {
		"mail_claim_subject":           "Confirm your stay at %(property)s (link valid 30 min)",
		"mail_claim_resend_subject":    "New link: confirm your stay at %(property)s",
		"mail_claim_preheader":         "Add guest details and sign (~2 min per guest).",
		"mail_claim_resend_preheader":  "Your new check-in link (valid 30 min).",
		"mail_claim_heading":           "Confirm your stay",
		"mail_claim_resend_heading":    "Your new check-in link",
		"mail_claim_intro":             "%(dates)s · Add guest details and sign (~2 min per guest).",
		"mail_claim_intro_done":        "%(dates)s · Everyone is already registered. Open your stay page anytime.",
		"mail_claim_action":            "Confirm my stay",
		"mail_link_fallback":           "Button not working? Open:",
		"mail_claim_fine_print":        "Valid 30 min. Need a PIN? Use the one from your host.",
		"mail_claim_fine_print_resend": "Replaces your previous link · Valid 30 min.",
	},
	"cs": {
		"mail_claim_subject":           "Potvrďte svůj pobyt – %(property)s (odkaz platí 30 minut)",
		"mail_claim_resend_subject":    "Nový odkaz: potvrďte svůj pobyt – %(property)s",
		"mail_claim_preheader":         "Vyplňte údaje hostů a podepište (asi 2 min na osobu).",
		"mail_claim_resend_preheader":  "Váš nový odkaz k check-inu (platí 30 min).",
		"mail_claim_heading":           "Potvrďte svůj pobyt",
		"mail_claim_resend_heading":    "Váš nový odkaz",
		"mail_claim_intro":             "%(dates)s · Vyplňte údaje hostů a podepište (asi 2 min na osobu).",
		"mail_claim_intro_done":        "%(dates)s · Všichni už jsou zaregistrovaní. Odkaz otevře stránku pobytu.",
		"mail_claim_action":            "Potvrdit můj pobyt",
		"mail_link_fallback":           "Nefunguje tlačítko? Otevřete:",
		"mail_claim_fine_print":        "Platí 30 min. Chce stránka PIN? Použijte ten od hostitele.",
		"mail_claim_fine_print_resend": "Nahrazuje předchozí odkaz · Platí 30 min.",
	},
	"de": {
		"mail_claim_subject":           "Bestätigen Sie Ihren Aufenthalt in %(property)s (Link 30 Min. gültig)",
		"mail_claim_resend_subject":    "Neuer Link: Bestätigen Sie Ihren Aufenthalt in %(property)s",
		"mail_claim_preheader":         "Gästedaten eintragen und unterschreiben (ca. 2 Min. pro Person).",
		"mail_claim_resend_preheader":  "Ihr neuer Check-in-Link (30 Min. gültig).",
		"mail_claim_heading":           "Aufenthalt bestätigen",
		"mail_claim_resend_heading":    "Ihr neuer Link",
		"mail_claim_intro":             "%(dates)s · Gästedaten eintragen und unterschreiben (ca. 2 Min. pro Person).",
		"mail_claim_intro_done":        "%(dates)s · Alle sind bereits registriert. Öffnen Sie jederzeit Ihre Aufenthaltsseite.",
		"mail_claim_action":            "Aufenthalt bestätigen",
		"mail_link_fallback":           "Schaltfläche funktioniert nicht? Link:",
		"mail_claim_fine_print":        "30 Min. gültig. PIN gefragt? Nutzen Sie die Ihres Gastgebers.",
		"mail_claim_fine_print_resend": "Ersetzt den vorherigen Link · 30 Min. gültig.",
	},
	"es": {
		"mail_claim_subject":           "Confirme su estancia en %(property)s (enlace válido 30 min)",
		"mail_claim_resend_subject":    "Nuevo enlace: confirme su estancia en %(property)s",
		"mail_claim_preheader":         "Añada los datos de cada huésped y firme (unos 2 min por persona).",
		"mail_claim_resend_preheader":  "Su nuevo enlace de check-in (válido 30 min).",
		"mail_claim_heading":           "Confirme su estancia",
		"mail_claim_resend_heading":    "Su nuevo enlace",
		"mail_claim_intro":             "%(dates)s · Añada los datos de cada huésped y firme (unos 2 min por persona).",
		"mail_claim_intro_done":        "%(dates)s · Todos ya están registrados. Abra su estancia cuando quiera.",
		"mail_claim_action":            "Confirmar mi estancia",
		"mail_link_fallback":           "¿No funciona el botón? Abra:",
		"mail_claim_fine_print":        "Válido 30 min. ¿Le pide un PIN? Use el de su anfitrión.",
		"mail_claim_fine_print_resend": "Sustituye al enlace anterior · Válido 30 min.",
	},
	"fr": {
		"mail_claim_subject":           "Confirmez votre séjour à %(property)s (lien valable 30 min)",
		"mail_claim_resend_subject":    "Nouveau lien : confirmez votre séjour à %(property)s",
		"mail_claim_preheader":         "Saisissez les informations de chaque voyageur et signez (~2 min par personne).",
		"mail_claim_resend_preheader":  "Votre nouveau lien de check-in (valable 30 min).",
		"mail_claim_heading":           "Confirmez votre séjour",
		"mail_claim_resend_heading":    "Votre nouveau lien",
		"mail_claim_intro":             "%(dates)s · Saisissez les informations de chaque voyageur et signez (~2 min par personne).",
		"mail_claim_intro_done":        "%(dates)s · Tout le monde est déjà enregistré. Ouvrez votre page de séjour à tout moment.",
		"mail_claim_action":            "Confirmer mon séjour",
		"mail_link_fallback":           "Le bouton ne marche pas ? Ouvrez :",
		"mail_claim_fine_print":        "Valable 30 min. Besoin d'un PIN ? Utilisez celui de votre hôte.",
		"mail_claim_fine_print_resend": "Remplace le lien précédent · Valable 30 min.",
	},
	"uk": {
		"mail_claim_subject":           "Підтвердьте проживання в %(property)s (посилання дійсне 30 хв)",
		"mail_claim_resend_subject":    "Нове посилання: підтвердьте проживання в %(property)s",
		"mail_claim_preheader":         "Заповніть дані кожного гостя та підпишіть (~2 хв на особу).",
		"mail_claim_resend_preheader":  "Ваше нове посилання для заїзду (дійсне 30 хв).",
		"mail_claim_heading":           "Підтвердьте проживання",
		"mail_claim_resend_heading":    "Ваше нове посилання",
		"mail_claim_intro":             "%(dates)s · Заповніть дані кожного гостя та підпишіть (~2 хв на особу).",
		"mail_claim_intro_done":        "%(dates)s · Усіх уже зареєстровано. Відкрийте сторінку проживання в будь-який момент.",
		"mail_claim_action":            "Підтвердити проживання",
		"mail_link_fallback":           "Кнопка не працює? Відкрийте:",
		"mail_claim_fine_print":        "Дійсне 30 хв. Потрібен PIN? Використайте той, що від господаря.",
		"mail_claim_fine_print_resend": "Замінює попереднє посилання · Дійсне 30 хв.",
	},
}

func claimText(lang, key string, args Args) string {
	table := claimCatalogue[GuestLanguage(lang)]
	text, ok := table[key]
	if !ok {
		text = claimCatalogue["en"][key]
	}
	if len(args) == 0 {
		return text
	}
	if out, ok := pyFormat(text, args); ok {
		return out
	}
	return text
}
