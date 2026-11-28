package guest

import "testing"

func TestGuideWifiCopyText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		steps []string
		want  string
	}{
		{name: "en", steps: []string{"Network: HomeWiFi", "Password: guest-pass-123"}, want: "guest-pass-123"},
		{name: "cs", steps: []string{"Heslo: tajne123"}, want: "tajne123"},
		{name: "de", steps: []string{"Passwort: geheim"}, want: "geheim"},
		{name: "es", steps: []string{"Contraseña: clave1"}, want: "clave1"},
		{name: "uk", steps: []string{"Пароль: секрет"}, want: "секрет"},
		{name: "vi", steps: []string{"Mật khẩu: abc"}, want: "abc"},
		{name: "equals", steps: []string{"Password=wifi99"}, want: "wifi99"},
		{name: "empty_rhs_next", steps: []string{"Password:", "guest-pass-123"}, want: "guest-pass-123"},
		{name: "network_only", steps: []string{"Network: HomeWiFi"}, want: ""},
		{name: "bypass", steps: []string{"Use the bypass switch"}, want: ""},
		{name: "passport", steps: []string{"Bring your passport"}, want: ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := guideWifiCopyText(tc.steps)
			if got != tc.want {
				t.Fatalf("guideWifiCopyText() = %q, want %q", got, tc.want)
			}
		})
	}
}
