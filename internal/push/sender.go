package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Delivering one push message: RFC 8030's POST, carrying an aes128gcm body
// (RFC 8291) and a VAPID Authorization header (RFC 8292).

const (
	// DefaultTTL is how long a push service keeps an undelivered message. A
	// person away from the browser still wants to hear a decision was waiting
	// a day later; an older one has been settled or gone stale.
	DefaultTTL = 24 * time.Hour

	// sendTimeout bounds one delivery. A push service that has not answered in
	// this long is a transient failure the caller retries.
	sendTimeout = 10 * time.Second

	// maxResponseBody bounds how much of a push service's answer is read. The
	// bridge records only the status code, but the body must be drained so the
	// connection is reusable.
	maxResponseBody = 4 << 10

	// contentEncoding is the only content coding a push message may use
	// (RFC 8291 §4).
	contentEncoding = "aes128gcm"
)

var (
	// ErrGone is a push service that no longer knows the subscription: a 404
	// or 410, which RFC 8030 §5 says means the endpoint is dead. The caller
	// removes the subscription rather than retrying it.
	ErrGone = errors.New("push: the subscription is gone")

	// ErrRefused is a delivery the sender will not attempt: a non-https
	// endpoint, a key that is not on P-256, a payload that does not fit.
	ErrRefused = errors.New("push: the delivery was refused")
)

// StatusError is a push service that answered something other than a success.
// Its body is never kept: a push service's text is the push service's, and a
// status code is all the bridge records.
type StatusError struct {
	Code int
	// RetryAfter is the push service's Retry-After, when it sent a usable one.
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("push: the push service answered %d", e.Code)
}

// Message is one delivery to one subscription.
type Message struct {
	// Endpoint is the subscription's push resource: an https URL.
	Endpoint string
	// P256DH is the subscription's public key and Auth its authentication
	// secret, both as the browser handed them over.
	P256DH []byte
	Auth   []byte
	// Payload is the plaintext; it is encrypted before it is sent.
	Payload []byte
	// Private is the application server's VAPID signing key (a P-256 scalar)
	// and Subject its contact URI, which RFC 8292 §2.1 allows to be empty.
	Private []byte
	Subject string
	// TTL is how long the push service keeps the message. Zero is DefaultTTL.
	TTL time.Duration
}

// Sender delivers Web Push messages. It holds no key of its own: a caller
// passes the VAPID key with each message, so rotating the key is the caller's
// write and this type holds nothing that would survive it.
//
// It is safe for concurrent use. Signers are cached per key because minting a
// VAPID token is a signature, and RFC 8292 §5 asks a server to reuse tokens.
type Sender struct {
	// Client performs the delivery. Nil means a client that refuses redirects
	// and bounds each request by sendTimeout; a test injects one.
	Client *http.Client
	// Now is the clock the VAPID token's expiry is measured by. Nil is
	// time.Now; a test pins it.
	Now func() time.Time
	// Rand is where the salt and the ephemeral key exchange key come from.
	// Nil is crypto/rand.
	Rand io.Reader

	mu      sync.Mutex
	signers map[string]*signer
}

// NewSender returns a sender with the production client: no redirects, and a
// timeout on every request.
func NewSender() *Sender {
	return &Sender{}
}

// client answers the HTTP client a delivery uses.
func (s *Sender) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{
		Timeout: sendTimeout,
		// A push service that redirects would move a message to an address the
		// subscription never named. RFC 8030 gives no reason to follow one, so
		// the redirect is the answer and the delivery fails.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sender) random() io.Reader {
	if s.Rand != nil {
		return s.Rand
	}
	return rand.Reader
}

// signerFor answers the signer for one key and subject, building it the first
// time it is seen. The cache is keyed by the key's bytes so a rotated key gets
// a signer of its own and no token is ever reused across keys.
func (s *Sender) signerFor(private []byte, subject string) (*signer, error) {
	if len(private) != p256PrivateKeySize {
		return nil, fmt.Errorf("%w: the signing key is %d octets, not %d", ErrBadSigningKey, len(private), p256PrivateKeySize)
	}
	key := string(private) + "\x00" + subject
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, ok := s.signers[key]; ok {
		return held, nil
	}
	built, err := newSigner(private, subject)
	if err != nil {
		return nil, err
	}
	if s.signers == nil {
		s.signers = map[string]*signer{}
	}
	s.signers[key] = built
	return built, nil
}

// Send encrypts and delivers one message, and answers what the push service
// said. An answer that is not a success is a *StatusError, or ErrGone for a
// subscription the service has forgotten.
func (s *Sender) Send(ctx context.Context, msg Message) error {
	// Revalidate the destination on every send, never only when it was
	// stored: the record could have been changed since, and a delivery must
	// never go somewhere the policy would not have accepted.
	if _, err := originOf(msg.Endpoint); err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	sg, err := s.signerFor(msg.Private, msg.Subject)
	if err != nil {
		return err
	}

	// RFC 8292 §3.2: the signing key must not also be the key exchange key, so
	// every message gets a fresh ephemeral one.
	ephemeral, err := ecdh.P256().GenerateKey(s.random())
	if err != nil {
		return fmt.Errorf("push: generate the key exchange key: %w", err)
	}
	salt := make([]byte, saltSize)
	if _, err := io.ReadFull(s.random(), salt); err != nil {
		return fmt.Errorf("push: generate the salt: %w", err)
	}
	body, err := Encrypt(ephemeral, msg.P256DH, msg.Auth, salt, msg.Payload)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	authorization, err := sg.authorization(msg.Endpoint, s.now())
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}

	ttl := msg.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, msg.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	req.Header.Set("Content-Encoding", contentEncoding)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.FormatInt(int64(ttl/time.Second), 10))
	req.Header.Set("Authorization", authorization)
	req.Header.Set("User-Agent", "marshal-webbridge")

	resp, err := s.client().Do(req)
	if err != nil {
		// A refused redirect arrives here as a CheckRedirect error; it is a
		// permanent refusal, not a service that was down.
		if errors.Is(err, http.ErrUseLastResponse) {
			return fmt.Errorf("%w: the push service redirected", ErrRefused)
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))

	switch {
	case resp.StatusCode/100 == 2:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	default:
		return &StatusError{Code: resp.StatusCode, RetryAfter: retryAfter(resp.Header)}
	}
}

// Retryable reports whether a failed delivery is worth another attempt: a push
// service that was unreachable, a server fault, or a rate limit. A subscription
// the service has forgotten and a request it will always refuse are not.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrGone) || errors.Is(err, ErrRefused) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var status *StatusError
	if errors.As(err, &status) {
		return status.Code == http.StatusRequestTimeout ||
			status.Code == http.StatusTooEarly ||
			status.Code == http.StatusTooManyRequests ||
			status.Code >= 500
	}
	// Anything else is a transport failure: DNS, TLS, a closed connection.
	return true
}

// retryAfter reads a Retry-After header, which the push service may send in
// seconds or as a date. An unreadable one is no wait at all, and the caller's
// own backoff applies.
func retryAfter(header http.Header) time.Duration {
	value := header.Get("Retry-After")
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		if seconds > int(24*time.Hour/time.Second) {
			seconds = int(24 * time.Hour / time.Second)
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if wait := time.Until(when); wait > 0 {
			return wait
		}
	}
	return 0
}
