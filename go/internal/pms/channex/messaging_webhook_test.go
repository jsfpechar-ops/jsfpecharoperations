package channex

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"testing"
)

func TestListMessageThreadsFixture(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, readFixture(t, "message_thread.json"))
	threads, err := c.ListMessageThreads(bg, "p-1")
	expect(t, err == nil && len(threads) == 2, "threads %v err %v", threads, err)
	expect(t, threads[0].ID == "7a2b3c00-0000-4000-8000-000000000101" && threads[0].BookingID == "5f1c2a00-0000-4000-8000-000000000001", "thread0 %+v", threads[0])
	expect(t, threads[1].BookingID == "" && threads[1].OTAName == "Airbnb", "null booking_id should be empty: %+v", threads[1])
	u, _ := url.ParseRequestURI((<-ch).uri)
	expect(t, u.Path == "/api/v1/message_threads" && u.Query().Get("filter[property_id]") == "p-1", "uri %s", u.RawQuery)
}

func TestGetMessageThreadAndMessages(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":{"id":"t-1","type":"message_thread","attributes":{"property_id":"p-1","booking_id":"bk-1","ota_name":"Airbnb"}}}`)
	th, err := c.GetMessageThread(bg, "t-1")
	expect(t, err == nil && th.ID == "t-1" && th.BookingID == "bk-1", "thread %+v err %v", th, err)
	expect(t, (<-ch).uri == "/api/v1/message_threads/t-1", "thread uri")

	c2, ch2 := recordingClient(t, http.StatusOK, `{"data":[{"id":"m-1","type":"message","attributes":{"sender":"guest","message":"Hello","inserted_at":"2026-12-08T10:00:00Z"}}]}`)
	msgs, err := c2.ListThreadMessages(bg, "t-1")
	expect(t, err == nil && len(msgs) == 1 && msgs[0].ID == "m-1" && msgs[0].ThreadID == "t-1", "messages %+v err %v", msgs, err)
	expect(t, msgs[0].Body == "Hello" && msgs[0].Sender == "guest", "message fields %+v", msgs[0])
	expect(t, (<-ch2).uri == "/api/v1/message_threads/t-1/messages", "messages uri")
}

func TestSendMessagesBodyShape(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{}`)
	expect(t, c.SendThreadMessage(bg, "t-1", "Hi") == nil, "thread send")
	got := <-ch
	expect(t, got.method == http.MethodPost && got.uri == "/api/v1/message_threads/t-1/messages", "thread send %s %s", got.method, got.uri)
	expect(t, got.body == `{"message":{"message":"Hi"}}`, "thread body %s", got.body)

	expect(t, c.SendBookingMessage(bg, "bk-1", "Hi") == nil, "booking send")
	got = <-ch
	expect(t, got.uri == "/api/v1/bookings/bk-1/messages" && got.body == `{"message":{"message":"Hi"}}`, "booking send %s %s", got.uri, got.body)
}

func TestReviewsListAndReplyBody(t *testing.T) {
	c, ch := recordingClient(t, http.StatusOK, `{"data":[{"id":"rv-1","type":"review","attributes":{"property_id":"p-1","booking_id":"bk-1","ota_name":"Airbnb","score":9,"comment":"Nice"}}]}`)
	revs, err := c.ListReviews(bg, "p-1")
	expect(t, err == nil && len(revs) == 1 && revs[0].ID == "rv-1" && revs[0].Score == 9, "reviews %+v err %v", revs, err)
	u, _ := url.ParseRequestURI((<-ch).uri)
	expect(t, u.Path == "/api/v1/reviews" && u.Query().Get("filter[property_id]") == "p-1", "reviews uri %s", u.RawQuery)

	c2, ch2 := recordingClient(t, http.StatusOK, `{}`)
	expect(t, c2.ReplyReview(bg, "rv-1", "Thanks") == nil, "reply failed")
	got := <-ch2
	expect(t, got.uri == "/api/v1/reviews/rv-1/reply" && got.body == `{"reply":{"reply":"Thanks"}}`, "reply %s %s", got.uri, got.body)
}

func signHex(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyWebhookSignature(t *testing.T) {
	const secret = "synthetic-webhook-secret"
	body := []byte(`{"event":"review"}`)
	sig := signHex(secret, body)
	expect(t, VerifyWebhookSignature(secret, sig, body), "raw hex rejected")
	expect(t, VerifyWebhookSignature(secret, "sha256="+sig, body), "sha256= prefixed header rejected")
	expect(t, !VerifyWebhookSignature(secret, sig, []byte(`{"event":"x"}`)), "tampered body accepted")
	expect(t, !VerifyWebhookSignature(secret, "00"+sig[2:], body), "tampered signature accepted")
	expect(t, !VerifyWebhookSignature(secret, sig, body[:0]), "empty body with real signature accepted")
	expect(t, !VerifyWebhookSignature("other-secret", sig, body), "wrong secret accepted")
	expect(t, !VerifyWebhookSignature("", sig, body), "empty secret accepted")
	expect(t, !VerifyWebhookSignature(secret, "", body), "empty header accepted")
}

func TestParseWebhookEventFixture(t *testing.T) {
	ev, err := ParseWebhookEvent([]byte(readFixture(t, "review_webhook.json")))
	expect(t, err == nil && ev.Event == "review" && ev.ObjectID == "5f1c2a00-0000-4000-8000-0000000000e1", "review %+v err %v", ev, err)
	expect(t, ev.PropertyID == "5f1c2a00-0000-4000-8000-0000000000a1" && ev.BookingID == "5f1c2a00-0000-4000-8000-000000000001", "review ids %+v", ev)
}

func TestParseWebhookBookingRevision(t *testing.T) {
	ev, err := ParseWebhookEvent([]byte(`{"event":"booking","property_id":"p-1","payload":{"id":"x-1","booking_id":"bk-7","revision_id":"rev-7"}}`))
	expect(t, err == nil && ev.ObjectID == "rev-7" && ev.BookingID == "bk-7" && ev.PropertyID == "p-1", "booking %+v err %v", ev, err)
}

func TestParseWebhookARIUserID(t *testing.T) {
	ev, err := ParseWebhookEvent([]byte(`{"event":"ari","user_id":"u-9","property_id":"p-1","payload":{"id":"ari-1","property_id":"p-1"}}`))
	expect(t, err == nil && ev.UserID == "u-9" && ev.ObjectID == "ari-1", "ari %+v err %v", ev, err)
}

func TestParseWebhookMessageThreadAssigned(t *testing.T) {
	ev, err := ParseWebhookEvent([]byte(`{"event":"message_thread_booking_assigned","property_id":"p-1","payload":{"booking_id":"bk-3","message_thread_id":"t-3"}}`))
	expect(t, err == nil && ev.BookingID == "bk-3" && ev.MessageThreadID == "t-3" && ev.ObjectID == "bk-3", "assigned %+v err %v", ev, err)
}

func TestParseWebhookRejectsUnknownAndMalformed(t *testing.T) {
	_, err := ParseWebhookEvent([]byte(`{"event":"nope"}`))
	expect(t, err != nil, "unknown event accepted")
	_, err = ParseWebhookEvent([]byte(`{`))
	expect(t, err != nil, "malformed body accepted")
}
