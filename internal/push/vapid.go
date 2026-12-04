package push

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Voluntary Application Server Identification, RFC 8292.
//
// An application server signs a JWT with a P-256 ECDSA key and sends the
// token, and the public key that verifies it, in the Authorization header of
// every push message. The public key is also what a browser subscribes with:
// a subscription created with an applicationServerKey is restricted to
// messages signed by that key, which is why rotating the key means every
// device subscribes again (RFC 8292 §4.2).

const (
	// vapidTokenLifetime is how long a token is good for. RFC 8292 §2 forbids
	// an "exp" more than 24 hours after the request; half that leaves room for
	// a token minted just before a clock skews.
	vapidTokenLifetime = 12 * time.Hour

	// vapidRenewBefore is how long before a token expires it is replaced, so a
	// message is never sent with a token that lapses in flight.
	vapidRenewBefore = time.Hour

	// p256PrivateKeySize is a P-256 scalar in the fixed width the stored key
	// uses, so a key file has one shape.
	p256PrivateKeySize = 32
)

// vapidHeader is the JWS header RFC 8292 §2 requires: a JWT signed with ES256.
// It is a constant because it is the same for every token, and the RFC's own
// example (Appendix  figure 2) spells these exact bytes.
var vapidHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))

// ErrBadSigningKey is a stored VAPID private key that is not a P-256 scalar.
var ErrBadSigningKey = errors.New("push: the signing key is not a P-256 private key")

// GenerateKeys makes a new VAPID key pair: the private key as a 32-octet
// scalar, and its public key in the uncompressed form RFC 8292 §3.2 puts in
// the "k" parameter and a browser subscribes with.
//
// Rotating to a new pair invalidates every subscription made with the old one,
// so the caller asks the person before it does.
func GenerateKeys() (private, public []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("push: generate a signing key: %w", err)
	}
	public, err = key.PublicKey.Bytes()
	if err != nil {
		return nil, nil, fmt.Errorf("push: encode the signing key: %w", err)
	}
	return key.D.FillBytes(make([]byte, p256PrivateKeySize)), public, nil
}

// PublicKey answers the uncompressed public key of a stored VAPID private key,
// so a daemon that holds only the private half still knows what to tell a
// browser to subscribe with.
func PublicKey(private []byte) ([]byte, error) {
	key, err := parsePrivateKey(private)
	if err != nil {
		return nil, err
	}
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("push: encode the signing key: %w", err)
	}
	return public, nil
}

// parsePrivateKey reads a stored scalar as a P-256 signing key.
func parsePrivateKey(private []byte) (*ecdsa.PrivateKey, error) {
	if len(private) != p256PrivateKeySize {
		return nil, fmt.Errorf("%w: it is %d octets, not %d", ErrBadSigningKey, len(private), p256PrivateKeySize)
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), private)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSigningKey, err)
	}
	return key, nil
}

// vapidClaims is the JWT body of RFC 8292 §2: the push service's origin, the
// expiry, and the application server's contact when it publishes one.
type vapidClaims struct {
	Audience string
	Expiry   int64
	Subject  string
}

// body is the JWT body's JSON. The field order is the RFC's example's, so the
// encoded bytes of a claim set match what its Appendix figure 2 shows.
func (c vapidClaims) body() ([]byte, error) {
	return json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub,omitempty"`
	}{Aud: c.Audience, Exp: c.Expiry, Sub: c.Subject})
}

// signingInput is the JWS Signing Input: the encoded header, a dot, and the
// encoded body.
func (c vapidClaims) signingInput() (string, error) {
	body, err := c.body()
	if err != nil {
		return "", fmt.Errorf("push: encode the VAPID claims: %w", err)
	}
	return vapidHeader + "." + base64.RawURLEncoding.EncodeToString(body), nil
}

// verify checks a token's signature against an uncompressed public key. The
// package only signs in production; verification exists so the RFC's example
// token can be checked against its own key in the tests, which is what says
// this implementation agrees with the specification rather than with itself.
func verify(signingInput string, signature, publicKey []byte) error {
	if len(publicKey) != p256PublicKeySize {
		return fmt.Errorf("push: a VAPID public key is %d octets, not %d", len(publicKey), p256PublicKeySize)
	}
	if len(signature) != 2*p256PrivateKeySize {
		return fmt.Errorf("push: an ES256 signature is %d octets, not %d", len(signature), 2*p256PrivateKeySize)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), publicKey)
	if err != nil {
		return fmt.Errorf("push: the VAPID public key is not on P-256: %v", err)
	}
	digest := sha256.Sum256([]byte(signingInput))
	r := new(big.Int).SetBytes(signature[:p256PrivateKeySize])
	s := new(big.Int).SetBytes(signature[p256PrivateKeySize:])
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return errors.New("push: the VAPID signature does not verify")
	}
	return nil
}

// signer signs VAPID tokens for one application server, keeping each token for
// as long as it is good for: RFC 8292 §5 asks a server to reuse tokens so a
// push service can cache the signature check.
//
// It is guarded by a mutex because deliveries run concurrently.
type signer struct {
	key     *ecdsa.PrivateKey
	subject string

	mu     sync.Mutex
	tokens map[string]vapidToken
}

// vapidToken is one audience's token and when it stops being usable.
type vapidToken struct {
	value   string
	expires time.Time
}

// newSigner parses the stored key. An empty subject is allowed: RFC 8292 §2.1
// makes "sub" optional.
func newSigner(private []byte, subject string) (*signer, error) {
	key, err := parsePrivateKey(private)
	if err != nil {
		return nil, err
	}
	return &signer{key: key, subject: subject, tokens: map[string]vapidToken{}}, nil
}

// authorization is the header value for one push resource: the token and the
// public key that signs it, as RFC 8292 §2 spells them.
func (s *signer) authorization(endpoint string, now time.Time) (string, error) {
	audience, err := originOf(endpoint)
	if err != nil {
		return "", err
	}
	token, err := s.token(audience, now)
	if err != nil {
		return "", err
	}
	public, err := s.key.PublicKey.Bytes()
	if err != nil {
		return "", fmt.Errorf("push: encode the signing key: %w", err)
	}
	return "vapid t=" + token + ", k=" + base64.RawURLEncoding.EncodeToString(public), nil
}

// token answers the cached token for audience, minting one when there is none
// or the held one is close to lapsing.
func (s *signer) token(audience string, now time.Time) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, ok := s.tokens[audience]; ok && now.Add(vapidRenewBefore).Before(held.expires) {
		return held.value, nil
	}
	expires := now.Add(vapidTokenLifetime)
	claims := vapidClaims{Audience: audience, Expiry: expires.Unix(), Subject: s.subject}
	input, err := claims.signingInput()
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(input))
	r, sig, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		return "", fmt.Errorf("push: sign the VAPID token: %w", err)
	}
	// ES256 is the fixed-width R || S form, not the ASN.1 form ecdsa.Sign's
	// big.Ints would encode to (RFC 7518 §3.4).
	raw := make([]byte, 2*p256PrivateKeySize)
	r.FillBytes(raw[:p256PrivateKeySize])
	sig.FillBytes(raw[p256PrivateKeySize:])
	value := input + "." + base64.RawURLEncoding.EncodeToString(raw)
	s.tokens[audience] = vapidToken{value: value, expires: expires}
	return value, nil
}

// originOf answers the serialization of a push resource's origin (RFC 6454,
// §6.1), which RFC 8292 §2 requires as the "aud" claim: scheme, host and port,
// with no path. A push service is bound to one origin, so every subscription
// it serves reuses one token.
func originOf(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("push: the endpoint is not a URL: %w", err)
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("push: an endpoint must be https, not %q", u.Scheme)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}
