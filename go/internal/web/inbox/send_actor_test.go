package inbox

import "testing"

func TestHostSendActor(t *testing.T) {
	if got := HostSendActor(""); got != SendActorHostManualApprove {
		t.Fatalf("draft sent as written = %q, want %q", got, SendActorHostManualApprove)
	}
	if got := HostSendActor("edited reply"); got != SendActorHostManualSend {
		t.Fatalf("edited draft = %q, want %q", got, SendActorHostManualSend)
	}
}
