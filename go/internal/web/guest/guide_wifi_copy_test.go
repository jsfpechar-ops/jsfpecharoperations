package guest

import "testing"

func TestGuideWifiCopyText(t *testing.T) {
	t.Parallel()
	const sample = "Network: HomeWiFi\nPassword: guest-pass-123"
	got := guideWifiCopyText([]string{"Network: HomeWiFi", "Password: guest-pass-123"})
	if got != "guest-pass-123" {
		t.Fatalf("guideWifiCopyText(%q) = %q, want guest-pass-123", sample, got)
	}
	if got := guideWifiCopyText([]string{"Heslo: tajne123"}); got != "tajne123" {
		t.Fatalf("heslo line = %q", got)
	}
	if got := guideWifiCopyText([]string{"Network: HomeWiFi"}); got != "" {
		t.Fatalf("network only = %q, want empty", got)
	}
}
