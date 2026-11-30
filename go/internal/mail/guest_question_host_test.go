package mail

import (
	"strings"
	"testing"
)

// Copied from guest_handoff.build_mail via App (HOST_MAIL_LANGUAGE=en).
const (
	wantSubject = "A guest at Test Flat has a question for you"
	wantText    = "A guest at Test Flat asked something not in your guide yet. Reply in UbyHost and they will see it right away.\n\nAnswer the question: https://ubyhost.example/apartments/11/guide/questions\n\n--\nUbyHost\nSent once per batch of open questions."
)

func TestBuildGuestQuestionHostMailMatchesPython(t *testing.T) {
	got := BuildGuestQuestionHostMail("https://ubyhost.example", "Test Flat", "https://ubyhost.example/apartments/11/guide/questions")
	if got.Subject != wantSubject {
		t.Fatalf("subject %q", got.Subject)
	}
	if got.Text != wantText {
		t.Fatalf("text %q", got.Text)
	}
	if !strings.HasPrefix(got.HTML, "<!doctype html>\n<html lang=\"en\">") {
		t.Fatal("html shell")
	}
}
