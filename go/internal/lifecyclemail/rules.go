package lifecyclemail

const (
	// maxLateDays is MAX_LATE_DAYS.
	maxLateDays = 30
	// sendHourLocal is SEND_HOUR_LOCAL.
	sendHourLocal = 9
	// maxTotalTips caps setup tips per host across the entire trial.
	maxTotalTips = 3
	// LastRunKey is LAST_RUN_KEY, the settings row holding the last local day run.
	LastRunKey = "lifecycle_mail_last_day"
	// suppressionScope is SUPPRESSION_SCOPE.
	suppressionScope = "onboarding"
)

// trigger is one entry of TRIGGERS: the kind and the days after its anchor.
type trigger struct {
	kind string
	days int
}

var triggers = []trigger{
	{"lifecycle_no_property", 1},
	{"lifecycle_no_calendar", 3},
	{"lifecycle_no_guest", 7},
	{"lifecycle_no_ubyport", 7},
}

const (
	firstLogin = "COALESCE((SELECT MIN(au.at) FROM audit au WHERE au.owner_user_id = u.id " +
		"AND au.action IN ('login', 'two_factor_login')), u.last_login_at)"
	firstProperty = "(SELECT MIN(a.created_at) FROM apartment a WHERE a.owner_user_id = u.id AND a.archived_at IS NULL)"
	hasRealGuest  = "EXISTS (SELECT 1 FROM reservation r JOIN apartment a ON a.id = r.apartment_id " +
		"WHERE a.owner_user_id = u.id AND a.archived_at IS NULL " +
		"AND r.archived_at IS NULL AND r.registration_completed_at IS NOT NULL " +
		"AND COALESCE(r.source, '') != 'demo')"
	noTip3Sent = "NOT EXISTS (SELECT 1 FROM lifecycle_mail_sent m " +
		"WHERE m.user_account_id = u.id AND m.kind IN ('lifecycle_no_guest', 'lifecycle_no_ubyport'))"
)

// rule is one _RULES entry: the anchor timestamp and the condition that makes the tip eligible.
type rule struct{ anchor, moot string }

var rules = map[string]rule{
	"lifecycle_no_property": {
		firstLogin,
		"NOT EXISTS (SELECT 1 FROM apartment a WHERE a.owner_user_id = u.id AND a.archived_at IS NULL)",
	},
	"lifecycle_no_calendar": {
		firstProperty,
		"NOT EXISTS (SELECT 1 FROM ical_feed f JOIN apartment a ON a.id = f.apartment_id " +
			"WHERE a.owner_user_id = u.id AND a.archived_at IS NULL AND f.active = 1) " +
			"AND NOT EXISTS (SELECT 1 FROM reservation r JOIN apartment a ON a.id = r.apartment_id " +
			"WHERE a.owner_user_id = u.id AND a.archived_at IS NULL " +
			"AND r.archived_at IS NULL AND r.status = 'active' AND r.source = 'manual')",
	},
	"lifecycle_no_guest": {
		firstProperty,
		"NOT " + hasRealGuest + " AND " + noTip3Sent,
	},
	"lifecycle_no_ubyport": {
		firstProperty,
		hasRealGuest + " AND " + noTip3Sent +
			" AND NOT EXISTS (SELECT 1 FROM apartment a WHERE a.owner_user_id = u.id " +
			"AND a.archived_at IS NULL AND a.active = 1 " +
			"AND COALESCE(TRIM(a.uby_ws_user), '') != '' " +
			"AND COALESCE(TRIM(a.uby_idub), '') != '')",
	},
}
