package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// testSubscription is a subscription made by a fake browser: a P-256 key pair
// and a 16-octet authentication secret.
type testSubscription struct {
	private   *ecdh.PrivateKey
	public    []byte
	auth      []byte
	serverKey *ecdh.PrivateKey
}

// newTestSubscription makes one, using the RFC 8291 key pairs so the test has
// no randomness of its own.
func newTestSubscription(t *testing.T) testSubscription {
	t.Helper()
	private, err := ecdh.P256().GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate the subscription key: %v", err)
	}
	return testSubscription{
		private: private,
		public:  private.PublicKey().Bytes(),
		auth:    bytes.Repeat([]byte{0x5a}, authSecretSize),
	}
}

// vapidKey is a VAPID signing key for a test, and its subject.
func vapidKey(t *testing.T) (private []byte, subject string) {
	t.Helper()
	private, _, err := GenerateKeys()
	if err != nil {
		t.Fatalf("GenerateKeys: %v", err)
	}
	return private, "mailto:ops@example.com"
}

// received is one POST a test's push service took.
type received struct {
	method        string
	path          string
	encoding      string
	ttl           string
	authorization string
	body          []byte
}

// fakePushService is a push service that answers with status and records what
// it was sent. It is an httptest TLS server because a delivery must be https.
func fakePushService(t *testing.T, status int, answer string) (*httptest.Server, *[]received) {
	t.Helper()
	taken := &[]received{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*taken = append(*taken, received{
			method:        r.Method,
			path:          r.URL.Path,
			encoding:      r.Header.Get("Content-Encoding"),
			ttl:           r.Header.Get("TTL"),
			authorization: r.Header.Get("Authorization"),
			body:          body,
		})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	return server, taken
}

// senderFor builds a sender that trusts a test server's certificate and keeps
// the production redirect policy: a push service's redirect is the answer, not
// a forwarding address.
func senderFor(server *httptest.Server) *Sender {
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Sender{Client: client}
}

// TestSendCarriesOneEncryptedMessage covers the whole delivery: the RFC 8030
// POST, the aes128gcm body, and the VAPID header, all in one request.
func TestSendCarriesOneEncryptedMessage(t *testing.T) {
	server, taken := fakePushService(t, http.StatusCreated, "")
	sub := newTestSubscription(t)
	private, subject := vapidKey(t)

	payload := []byte(`{"title":"An agent needs you"}`)
	err := senderFor(server).Send(context.Background(), Message{
		Endpoint: server.URL + "/send/abc",
		P256DH:   sub.public,
		Auth:     sub.auth,
		Payload:  payload,
		Private:  private,
		Subject:  subject,
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if len(*taken) != 1 {
		t.Fatalf("the push service took %d requests, want 1", len(*taken))
	}
	got := (*taken)[0]
	if got.method != http.MethodPost {
		t.Errorf("method = %s, want POST", got.method)
	}
	if got.encoding != "aes128gcm" {
		t.Errorf("Content-Encoding = %q, want aes128gcm", got.encoding)
	}
	if got.ttl == "" {
		t.Error("the message carried no TTL")
	}
	// RFC 8292 §3: the Authorization header names the vapid scheme, a token
	// and the public key that signed it.
	if scheme, rest, ok := strings.Cut(got.authorization, " "); !ok || scheme != "vapid" {
		t.Fatalf("Authorization = %q, want the vapid scheme", got.authorization)
	} else if token, key, ok := strings.Cut(rest, ", k="); !ok {
		t.Fatalf("Authorization = %q, want t= and k=", got.authorization)
	} else {
		token, _ = strings.CutPrefix(token, "t=")
		parts := strings.Split(token, ".")
		if len(parts) != 3 {
			t.Fatalf("the VAPID token has %d parts, not 3", len(parts))
		}
		signature, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatalf("decode the VAPID signature: %v", err)
		}
		public, err := base64.RawURLEncoding.DecodeString(key)
		if err != nil {
			t.Fatalf("decode the VAPID key: %v", err)
		}
		if err := verify(parts[0]+"."+parts[1], signature, public); err != nil {
			t.Fatalf("the VAPID token does not verify: %v", err)
		}
		var claims struct {
			Aud string `json:"aud"`
			Sub string `json:"sub"`
		}
		if err := json.Unmarshal(decodeSegment(t, parts[1]), &claims); err != nil {
			t.Fatalf("decode the VAPID claims: %v", err)
		}
		if claims.Sub != subject {
			t.Errorf("sub = %q, want %q", claims.Sub, subject)
		}
		if claims.Aud != server.URL {
			t.Errorf("aud = %q, want the push service's origin %q", claims.Aud, server.URL)
		}
	}

	// The body is one aes128gcm record: the RFC's 86-octet header shape, with
	// this subscription's ephemeral key in the keyid.
	const headerLen = 16 + 4 + 1 + 65
	if len(got.body) < headerLen+1+16 {
		t.Fatalf("the body is %d octets, too short for one record", len(got.body))
	}
	if got.body[headerLen-66] != 65 {
		t.Errorf("the keyid is %d octets, want 65", got.body[headerLen-66])
	}
	if got.body[headerLen-65] != 0x04 {
		t.Errorf("the keyid does not start with the uncompressed-point prefix")
	}
	// And the plaintext is not in it: this is an encrypted message.
	if bytes.Contains(got.body, payload) {
		t.Error("the payload is in the body in cleartext")
	}
}

// TestSendDecryptsAtTheSubscription proves the encrypted body is what the
// subscription can actually open: the test plays the browser, running RFC
// 8291's receiving half over the wire's own bytes.
func TestSendDecryptsAtTheSubscription(t *testing.T) {
	server, taken := fakePushService(t, http.StatusCreated, "")
	sub := newTestSubscription(t)
	private, subject := vapidKey(t)
	payload := []byte("When I grow up, I want to be a watermelon")

	if err := senderFor(server).Send(context.Background(), Message{
		Endpoint: server.URL + "/send/abc",
		P256DH:   sub.public,
		Auth:     sub.auth,
		Payload:  payload,
		Private:  private,
		Subject:  subject,
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	body := (*taken)[0].body

	// Parse the record: salt, record size, keyid length, keyid, ciphertext.
	if len(body) < 21 {
		t.Fatalf("the body is %d octets", len(body))
	}
	salt := body[:16]
	keyIDLen := int(body[20])
	if len(body) < 21+keyIDLen {
		t.Fatalf("the keyid is %d octets, past the end of a %d-octet body", keyIDLen, len(body))
	}
	asPublic := body[21 : 21+keyIDLen]
	ciphertext := body[21+keyIDLen:]

	// The receiving half of RFC 8291 §3.4, as a browser runs it.
	asKey, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		t.Fatalf("the ephemeral public key: %v", err)
	}
	ecdhSecret, err := sub.private.ECDH(asKey)
	if err != nil {
		t.Fatalf("key agreement: %v", err)
	}
	cek, nonce := deriveKeys(ecdhSecret, sub.public, asPublic, sub.auth, salt)
	opened, err := gcmOpen(cek, nonce, ciphertext)
	if err != nil {
		t.Fatalf("open the record: %v", err)
	}
	want := append(append([]byte(nil), payload...), lastRecordDelimiter)
	if !bytes.Equal(opened, want) {
		t.Fatalf("the record opened to %q, want %q", opened, want)
	}
}

// gcmOpen is the receiving side's AES-GCM open, kept in the test so the
// package's production code is never asked to decrypt.
func gcmOpen(cek, nonce, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}

// TestSendRefusesAGoneSubscription covers the terminal answer: a 404 or 410
// means the endpoint is dead, and the caller removes it instead of retrying.
func TestSendRefusesAGoneSubscription(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server, _ := fakePushService(t, status, "gone")
			sub := newTestSubscription(t)
			private, subject := vapidKey(t)
			err := senderFor(server).Send(context.Background(), Message{
				Endpoint: server.URL + "/send/abc",
				P256DH:   sub.public,
				Auth:     sub.auth,
				Payload:  []byte("hi"),
				Private:  private,
				Subject:  subject,
			})
			if !errors.Is(err, ErrGone) {
				t.Fatalf("Send error = %v, want ErrGone", err)
			}
			if Retryable(err) {
				t.Error("a gone subscription was called retryable")
			}
		})
	}
}

// TestSendReportsATransientFailure covers the answers worth retrying, and the
// ones that are not.
func TestSendReportsATransientFailure(t *testing.T) {
	cases := []struct {
		status    int
		retryable bool
	}{
		{http.StatusInternalServerError, true},
		{http.StatusBadGateway, true},
		{http.StatusServiceUnavailable, true},
		{http.StatusTooManyRequests, true},
		{http.StatusRequestTimeout, true},
		{http.StatusBadRequest, false},
		{http.StatusForbidden, false},
		{http.StatusRequestEntityTooLarge, false},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server, _ := fakePushService(t, tc.status, "no")
			sub := newTestSubscription(t)
			private, subject := vapidKey(t)
			err := senderFor(server).Send(context.Background(), Message{
				Endpoint: server.URL + "/send/abc",
				P256DH:   sub.public,
				Auth:     sub.auth,
				Payload:  []byte("hi"),
				Private:  private,
				Subject:  subject,
			})
			var status *StatusError
			if !errors.As(err, &status) {
				t.Fatalf("Send error = %v, want a *StatusError", err)
			}
			if status.Code != tc.status {
				t.Errorf("status = %d, want %d", status.Code, tc.status)
			}
			if got := Retryable(err); got != tc.retryable {
				t.Errorf("Retryable = %v, want %v", got, tc.retryable)
			}
			// The push service's own words are never kept: only its code.
			if strings.Contains(err.Error(), "no") {
				t.Errorf("the error repeats the push service's body: %v", err)
			}
		})
	}
}

// TestSendRefusesARedirect covers the outbound policy at delivery time: a push
// service that redirects would move the message to an address the subscription
// never named.
func TestSendRefusesARedirect(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the delivery followed a redirect")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	// The redirecting service names a second address, which is never reached.
	redirecting := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/send/moved", http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()

	sub := newTestSubscription(t)
	private, subject := vapidKey(t)
	err := senderFor(redirecting).Send(context.Background(), Message{
		Endpoint: redirecting.URL + "/send/abc",
		P256DH:   sub.public,
		Auth:     sub.auth,
		Payload:  []byte("hi"),
		Private:  private,
		Subject:  subject,
	})
	if err == nil {
		t.Fatal("a redirecting push service was accepted")
	}
	if Retryable(err) {
		t.Error("a redirect was called retryable")
	}
}

// TestSendRefusesANonHTTPSEndpoint covers the policy check that runs on every
// send, not only when the subscription was stored.
func TestSendRefusesANonHTTPSEndpoint(t *testing.T) {
	sub := newTestSubscription(t)
	private, subject := vapidKey(t)
	for _, endpoint := range []string{
		"http://push.example.net/send/abc",
		"not a URL",
		"",
		"ftp://push.example.net/send/abc",
	} {
		err := NewSender().Send(context.Background(), Message{
			Endpoint: endpoint,
			P256DH:   sub.public,
			Auth:     sub.auth,
			Payload:  []byte("hi"),
			Private:  private,
			Subject:  subject,
		})
		if !errors.Is(err, ErrRefused) {
			t.Errorf("Send(%q) error = %v, want ErrRefused", endpoint, err)
		}
	}
}

// TestSendHonoursRetryAfter covers the push service's own wait.
func TestSendHonoursRetryAfter(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	sub := newTestSubscription(t)
	private, subject := vapidKey(t)
	err := senderFor(server).Send(context.Background(), Message{
		Endpoint: server.URL + "/send/abc",
		P256DH:   sub.public,
		Auth:     sub.auth,
		Payload:  []byte("hi"),
		Private:  private,
		Subject:  subject,
	})
	var status *StatusError
	if !errors.As(err, &status) {
		t.Fatalf("Send error = %v, want a *StatusError", err)
	}
	if status.RetryAfter != 30*time.Second {
		t.Errorf("RetryAfter = %v, want 30s", status.RetryAfter)
	}
}
