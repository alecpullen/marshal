package push

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// RFC 8292 §2.4's worked example, which is the one VAPID vector the RFC
// carries: a request header, the decoded JWT values, and the JWK that verifies
// the signature.
//
// ECDSA signatures are randomised, so the example's exact signature cannot be
// reproduced by any conforming signer. What the vector does pin is everything
// around it — the JWS header bytes, the claims encoding, the ES256 signature's
// shape, and the "k" parameter — so this test checks those against the RFC and
// verifies the RFC's own signature with this package's verifier. That last step
// is what says the two agree rather than agreeing with themselves.
const (
	rfc8292Token = "eyJ0eXAiOiJKV1QiLCJhbGciOiJFUzI1NiJ9." +
		"eyJhdWQiOiJodHRwczovL3B1c2guZXhhbXBsZS5uZXQiLCJleHAiOjE0NTM1MjM3NjgsInN1YiI6Im1haWx0bzpwdXNoQGV4YW1wbGUuY29tIn0." +
		"i3CYb7t4xfxCDquptFOepC9GAu_HLGkMlMuCGSK2rpiUfnK9ojFwDXb1JrErtmysazNjjvW2L9OkSSHzvoD1oA"
	rfc8292Key = "BA1Hxzyi1RUM1b5wjxsn7nGxAszw2u61m164i3MrAIxHF6YK5h4SDYic-dRuU_RCPCfA5aq9ojSwk5Y2EmClBPs"
)

// TestRFC8292ExampleTokenVerifies checks the RFC's example JWT against the
// public key the RFC publishes for it.
func TestRFC8292ExampleTokenVerifies(t *testing.T) {
	parts := strings.Split(rfc8292Token, ".")
	if len(parts) != 3 {
		t.Fatalf("the RFC 8292 example token has %d parts, not 3", len(parts))
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode the RFC 8292 example signature: %v", err)
	}
	public, err := base64.RawURLEncoding.DecodeString(rfc8292Key)
	if err != nil {
		t.Fatalf("decode the RFC 8292 example key: %v", err)
	}
	if err := verify(parts[0]+"."+parts[1], signature, public); err != nil {
		t.Fatalf("the RFC 8292 example token does not verify against its own key: %v", err)
	}

	// The same check with one bit flipped must fail: a verifier that accepts
	// everything would pass the step above.
	flipped := append([]byte(nil), signature...)
	flipped[len(flipped)-1] ^= 0x01
	if err := verify(parts[0]+"."+parts[1], flipped, public); err == nil {
		t.Fatal("a corrupted RFC 8292 signature verified")
	}
}

// TestRFC8292HeaderAndClaimsEncoding checks this package writes the exact JWS
// header and claims bytes the RFC's example decodes from.
func TestRFC8292HeaderAndClaimsEncoding(t *testing.T) {
	parts := strings.Split(rfc8292Token, ".")

	// RFC 8292 Appendix figure 2: JWT header = { "typ": "JWT", "alg": "ES256" }.
	if got, want := parts[0], vapidHeader; got != want {
		t.Errorf("JWS header = %q, want %q", got, want)
	}
	if decoded := decodeSegment(t, parts[0]); string(decoded) != `{"typ":"JWT","alg":"ES256"}` {
		t.Errorf("JWS header decodes to %s", decoded)
	}

	// The claims the example carries, encoded by this package.
	claims := vapidClaims{
		Audience: "https://push.example.net",
		Expiry:   1453523768,
		Subject:  "mailto:push@example.com",
	}
	input, err := claims.signingInput()
	if err != nil {
		t.Fatalf("encode the RFC 8292 claims: %v", err)
	}
	if got, want := input, parts[0]+"."+parts[1]; got != want {
		t.Errorf("signing input = %q, want the RFC's %q", got, want)
	}
	if decoded := decodeSegment(t, parts[1]); string(decoded) != `{"aud":"https://push.example.net","exp":1453523768,"sub":"mailto:push@example.com"}` {
		t.Errorf("claims decode to %s", decoded)
	}
}

// TestRFC8292KeyParameterIsThePublicKey checks the "k" parameter this package
// sends is the uncompressed public key of the signing key, base64url, which is
// what RFC 8292 §3.2 requires and what the RFC's example shows.
func TestRFC8292KeyParameterIsThePublicKey(t *testing.T) {
	// The RFC's example token was signed by a key whose public half it
	// publishes as both a JWK and the "k" parameter. Rebuilding the
	// uncompressed point from the JWK must give exactly "k".
	x := decodeSegment(t, "DUfHPKLVFQzVvnCPGyfucbECzPDa7rWbXriLcysAjEc")
	y := decodeSegment(t, "F6YK5h4SDYic-dRuU_RCPCfA5aq9ojSwk5Y2EmClBPs")
	if len(x) != 32 || len(y) != 32 {
		t.Fatalf("the JWK coordinates are %d and %d octets, not 32", len(x), len(y))
	}
	uncompressed := append(append([]byte{0x04}, x...), y...)
	if got, want := base64.RawURLEncoding.EncodeToString(uncompressed), rfc8292Key; got != want {
		t.Fatalf("the JWK's uncompressed point is %q, want the RFC's k parameter %q", got, want)
	}

	// And a key this package generates answers its own public key, in that
	// same uncompressed form.
	private, public, err := GenerateKeys()
	if err != nil {
		t.Fatalf("GenerateKeys: %v", err)
	}
	derived, err := PublicKey(private)
	if err != nil {
		t.Fatalf("PublicKey: %v", err)
	}
	if !bytes.Equal(derived, public) {
		t.Fatalf("PublicKey(private) = %x, want the generated %x", derived, public)
	}
	if len(public) != 65 || public[0] != 0x04 {
		t.Fatalf("the public key is %d octets starting %x, want 65 starting 04", len(public), public[:1])
	}
}

// TestAuthorizationHeaderShape checks the header value this package sends has
// the form RFC 8292 §3 defines: the "vapid" scheme, "t" carrying the token and
// "k" the key.
func TestAuthorizationHeaderShape(t *testing.T) {
	private, public, err := GenerateKeys()
	if err != nil {
		t.Fatalf("GenerateKeys: %v", err)
	}
	s, err := newSigner(private, "mailto:ops@example.com")
	if err != nil {
		t.Fatalf("newSigner: %v", err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	header, err := s.authorization("https://push.example.net/send/abc", now)
	if err != nil {
		t.Fatalf("authorization: %v", err)
	}
	scheme, params, ok := strings.Cut(header, " ")
	if !ok || scheme != "vapid" {
		t.Fatalf("header = %q, want the vapid scheme", header)
	}
	token, key, ok := strings.Cut(params, ", k=")
	if !ok {
		t.Fatalf("header = %q, want a t= and a k= parameter", header)
	}
	token, found := strings.CutPrefix(token, "t=")
	if !found {
		t.Fatalf("header = %q, want the first parameter to be t=", header)
	}
	if key != base64.RawURLEncoding.EncodeToString(public) {
		t.Fatalf("k = %q, want the signing key's public half %q",
			key, base64.RawURLEncoding.EncodeToString(public))
	}

	// The token must be good: the RFC's own audience is the endpoint's
	// origin, and the expiry is inside the 24 hours it allows.
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("the token has %d parts, not 3", len(parts))
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode the signature: %v", err)
	}
	if err := verify(parts[0]+"."+parts[1], signature, public); err != nil {
		t.Fatalf("the token does not verify against the k it was sent with: %v", err)
	}
	// The claims carry the endpoint's origin, the signer's subject, and an
	// expiry the clock sets, so the audience and subject are checked exactly
	// and the expiry by its bound.
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(decodeSegment(t, parts[1]), &claims); err != nil {
		t.Fatalf("decode the claims: %v", err)
	}
	if claims.Aud != "https://push.example.net" {
		t.Errorf("aud = %q, want the endpoint's origin https://push.example.net", claims.Aud)
	}
	if claims.Sub != "mailto:ops@example.com" {
		t.Errorf("sub = %q, want the signer's subject", claims.Sub)
	}
	if want := now.Add(vapidTokenLifetime).Unix(); claims.Exp != want {
		t.Errorf("exp = %d, want %d", claims.Exp, want)
	}
	if d := time.Unix(claims.Exp, 0).Sub(now); d > 24*time.Hour {
		t.Errorf("exp is %v after the request, more than the 24 hours RFC 8292 §2 allows", d)
	}
}

// TestTokenIsReusedUntilItIsCloseToExpiring covers RFC 8292 §5's advice to
// reuse a token, and the refresh before it lapses.
func TestTokenIsReusedUntilItIsCloseToExpiring(t *testing.T) {
	private, _, err := GenerateKeys()
	if err != nil {
		t.Fatalf("GenerateKeys: %v", err)
	}
	s, err := newSigner(private, "")
	if err != nil {
		t.Fatalf("newSigner: %v", err)
	}
	endpoint := "https://push.example.net/send/abc"
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	first, err := s.authorization(endpoint, now)
	if err != nil {
		t.Fatalf("authorization: %v", err)
	}
	again, err := s.authorization(endpoint, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("authorization: %v", err)
	}
	if first != again {
		t.Error("a token minted an hour ago was not reused")
	}

	// Inside vapidRenewBefore of the expiry, a new token is minted, so a
	// message never carries one that lapses in flight.
	late, err := s.authorization(endpoint, now.Add(vapidTokenLifetime-vapidRenewBefore+time.Minute))
	if err != nil {
		t.Fatalf("authorization: %v", err)
	}
	if late == first {
		t.Error("a token within an hour of its expiry was reused")
	}

	// A different push service is a different audience, so it gets its own.
	other, err := s.authorization("https://other.example.net/send/def", now)
	if err != nil {
		t.Fatalf("authorization: %v", err)
	}
	if other == first {
		t.Error("two push services shared one token")
	}
}

// TestSignerRefusesANonHTTPSOrigin covers the token's audience: a push
// resource is https by RFC 8030, and a token minted for another scheme would
// name an origin no push service has.
func TestSignerRefusesANonHTTPSOrigin(t *testing.T) {
	private, _, err := GenerateKeys()
	if err != nil {
		t.Fatalf("GenerateKeys: %v", err)
	}
	s, err := newSigner(private, "")
	if err != nil {
		t.Fatalf("newSigner: %v", err)
	}
	for _, endpoint := range []string{
		"http://push.example.net/send/abc",
		"not a URL",
		"",
	} {
		if _, err := s.authorization(endpoint, time.Now()); err == nil {
			t.Errorf("authorization(%q) minted a token", endpoint)
		}
	}
}

// TestBadSigningKey covers a stored key that is not a P-256 scalar: a truncated
// one, and one that is not on the curve. Both are refused where they are read,
// never used to sign.
func TestBadSigningKey(t *testing.T) {
	for _, private := range [][]byte{
		nil,
		make([]byte, 16),
		make([]byte, 32), // the zero scalar has no public key
	} {
		if _, err := newSigner(private, ""); err == nil {
			t.Errorf("newSigner(%d zero-ish octets) accepted the key", len(private))
		}
		if _, err := PublicKey(private); err == nil {
			t.Errorf("PublicKey(%d zero-ish octets) accepted the key", len(private))
		}
	}
}

// decodeSegment decodes one base64url JWS segment.
func decodeSegment(t *testing.T, segment string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		t.Fatalf("decode %q: %v", segment, err)
	}
	return raw
}
