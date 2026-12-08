package channex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"
)

const hmacTestSecret = "synthetic-channex-secret"

func channexSig(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyChannexHMACValidSingleSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"event":"booking_new"}`)
	sig := channexSig(hmacTestSecret, ts, body)
	expect(t, VerifyChannexHMAC(hmacTestSecret, ts, sig, body, now), "valid signature rejected")
	expect(t, VerifyChannexHMAC(hmacTestSecret, " "+ts+" ", sig, body, now), "padded timestamp rejected")
}

func TestVerifyChannexHMACKeyRotationAcceptsEitherSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"event":"review"}`)
	sig := channexSig(hmacTestSecret, ts, body)
	expect(t, VerifyChannexHMAC(hmacTestSecret, ts, sig+",deadbeef", body, now), "first of two signatures rejected")
	expect(t, VerifyChannexHMAC(hmacTestSecret, ts, "deadbeef,"+sig, body, now), "second of two signatures rejected")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, ts, "deadbeef,"+strings.Repeat("0", 64), body, now), "two wrong signatures accepted")
}

func TestVerifyChannexHMACReplayWindow(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"event":"ari"}`)
	sig := channexSig(hmacTestSecret, ts, body)
	expect(t, VerifyChannexHMAC(hmacTestSecret, ts, sig, body, now.Add(300*time.Second)), "300s old rejected")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, ts, sig, body, now.Add(301*time.Second)), "301s old accepted")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, ts, sig, body, now.Add(-301*time.Second)), "301s in future accepted")
}

func TestVerifyChannexHMACRejects(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ts := strconv.FormatInt(now.Unix(), 10)
	body := []byte(`{"event":"booking_new"}`)
	sig := channexSig(hmacTestSecret, ts, body)
	expect(t, !VerifyChannexHMAC(hmacTestSecret, ts, sig, []byte(`{"event":"x"}`), now), "tampered body accepted")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, ts+"1", sig, body, now), "tampered timestamp accepted")
	expect(t, !VerifyChannexHMAC("", ts, sig, body, now), "empty secret accepted")
	expect(t, !VerifyChannexHMAC("other-secret", ts, sig, body, now), "wrong secret accepted")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, "", sig, body, now), "missing timestamp accepted")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, "not-a-number", sig, body, now), "non-numeric timestamp accepted")
	expect(t, !VerifyChannexHMAC(hmacTestSecret, ts, "", body, now), "empty signature accepted")
}
