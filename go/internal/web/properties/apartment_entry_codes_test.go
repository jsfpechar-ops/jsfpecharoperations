package properties

import "testing"

func TestApartmentHasActiveLock(t *testing.T) {
	cases := []struct {
		name         string
		lockProvider string
		lockID       string
		want         bool
	}{
		{name: "disabled empty provider with retained lock_id", lockProvider: "", lockID: "lock-1", want: false},
		{name: "disabled whitespace provider with retained lock_id", lockProvider: "   ", lockID: "lock-1", want: false},
		{name: "unknown provider with lock_id", lockProvider: "other", lockID: "lock-1", want: false},
		{name: "ttlock without lock_id", lockProvider: "ttlock", lockID: "", want: false},
		{name: "ttlock with whitespace lock_id", lockProvider: "ttlock", lockID: "   ", want: false},
		{name: "ttlock with lock_id", lockProvider: "ttlock", lockID: "lock-1", want: true},
		{name: "ttlock with surrounding whitespace", lockProvider: " ttlock ", lockID: " lock-1 ", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := apartmentHasActiveLock(tc.lockProvider, tc.lockID); got != tc.want {
				t.Fatalf("apartmentHasActiveLock(%q, %q) = %v, want %v", tc.lockProvider, tc.lockID, got, tc.want)
			}
		})
	}
}

func TestDetailEntryCodesRequiresTTLockProvider(t *testing.T) {
	pool := testPool(t)
	adWorld(t, pool)
	p := &Pages{pool: pool, getenv: adEnv(nil), now: testClock}

	disabled, err := p.detailEntryCodes(t.Context(), "en", &detailApt{ID: adLoft, LockProvider: "", LockID: "lock-1"}, "", "", testNow, adEnv(nil))
	if err != nil {
		t.Fatalf("detailEntryCodes disabled: %v", err)
	}
	if disabled.HasLock {
		t.Fatal("disabled door codes with retained lock_id should have HasLock=false")
	}

	enabled, err := p.detailEntryCodes(t.Context(), "en", &detailApt{ID: adLoft, LockProvider: "ttlock", LockID: "lock-1"}, "", "", testNow, adEnv(nil))
	if err != nil {
		t.Fatalf("detailEntryCodes enabled: %v", err)
	}
	if !enabled.HasLock {
		t.Fatal("ttlock with lock_id should have HasLock=true")
	}
}
