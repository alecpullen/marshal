package push

import (
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"testing"
)

// unbase64 decodes a base64url value that the RFCs print with whitespace
// folded in for presentation. The values are checked in, not generated, so a
// typo in one is a test failure rather than a silently different vector.
func unbase64(t *testing.T, value string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(stripSpace(value))
	if err != nil {
		t.Fatalf("decode vector %q: %v", value, err)
	}
	return raw
}

// stripSpace removes the line-wrapping whitespace RFC 8291's Appendix A folds
// into its long base64url values.
func stripSpace(value string) string {
	out := make([]byte, 0, len(value))
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case ' ', '\n', '\r', '\t':
		default:
			out = append(out, value[i])
		}
	}
	return string(out)
}

// The inputs of RFC 8291 §5, whose intermediate values Appendix A prints in
// full. They are the one vector in the RFC that pins every step of the key
// schedule: the shared secret, the PRK, the info strings, the content
// encryption key, the nonce, the header and the ciphertext.
const (
	rfc8291Plaintext   = "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24"
	rfc8291ASPublic    = "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	rfc8291ASPrivate   = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfc8291UAPublic    = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfc8291UAPrivate   = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
	rfc8291Salt        = "DGv6ra1nlYgDCS1FRnbzlw"
	rfc8291AuthSecret  = "BTBZMqHH6r4Tts7J_aSIgg"
	rfc8291ECDHSecret  = "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs"
	rfc8291PRKKey      = "Snr3JMxaHVDXHWJn5wdC52WjpCtd2EIEGBykDcZW32k"
	rfc8291CEK         = "oIhVW04MRdy2XN9CiKLxTg"
	rfc8291Nonce       = "4h_95klXJ5E_qnoN"
	rfc8291Header      = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	rfc8291Ciphertext  = "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrdirN6GcG7sFz1y1sqLgVi1VhjVkHsUoEsbI_0LpXMuGvnzQ"
	rfc8291WholeRecord = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
)

// rfc8291Keys parses the RFC's two key pairs.
func rfc8291Keys(t *testing.T) (asPrivate, uaPublic *ecdh.PrivateKey, uaPublicBytes []byte) {
	t.Helper()
	asPrivate, err := ecdh.P256().NewPrivateKey(unbase64(t, rfc8291ASPrivate))
	if err != nil {
		t.Fatalf("RFC 8291 application server private key: %v", err)
	}
	uaPrivate, err := ecdh.P256().NewPrivateKey(unbase64(t, rfc8291UAPrivate))
	if err != nil {
		t.Fatalf("RFC 8291 user agent private key: %v", err)
	}
	return asPrivate, uaPrivate, unbase64(t, rfc8291UAPublic)
}

// TestRFC8291AppendixAIntermediateValues checks the key schedule of RFC 8291
// §3.4 against the intermediate values Appendix A prints, step by step. It is
// the vector named in `go test ./internal/push -count=1`'s output: a
// divergence here names the exact step that disagrees, rather than only the
// final ciphertext.
func TestRFC8291AppendixAIntermediateValues(t *testing.T) {
	// The application server's public key in the RFC is the one its private
	// key derives, which says the vector's own pairing is self-consistent.
	asPrivate, _, uaPublic := rfc8291Keys(t)
	asPublic := asPrivate.PublicKey().Bytes()
	if got, want := asPublic, unbase64(t, rfc8291ASPublic); string(got) != string(want) {
		t.Fatalf("RFC 8291 as_public = %x, want %x", got, want)
	}

	authSecret := unbase64(t, rfc8291AuthSecret)
	salt := unbase64(t, rfc8291Salt)

	// ECDH(as_private, ua_public) is the shared secret the RFC prints.
	uaKey, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		t.Fatalf("RFC 8291 user agent public key: %v", err)
	}
	ecdhSecret, err := asPrivate.ECDH(uaKey)
	if err != nil {
		t.Fatalf("RFC 8291 key agreement: %v", err)
	}
	if got, want := ecdhSecret, unbase64(t, rfc8291ECDHSecret); string(got) != string(want) {
		t.Errorf("RFC 8291 ecdh_secret = %x, want %x", got, want)
	}

	// PRK_key = HMAC-SHA-256(auth_secret, ecdh_secret)
	if prkKey := hmacSHA256(authSecret, ecdhSecret); string(prkKey) != string(unbase64(t, rfc8291PRKKey)) {
		t.Errorf("RFC 8291 PRK_key = %x, want %x", prkKey, unbase64(t, rfc8291PRKKey))
	}

	// The whole schedule: CEK and NONCE, which Appendix A prints too.
	cek, nonce := deriveKeys(ecdhSecret, uaPublic, asPublic, authSecret, salt)
	if got, want := cek, unbase64(t, rfc8291CEK); string(got) != string(want) {
		t.Errorf("RFC 8291 CEK = %x, want %x", got, want)
	}
	if got, want := nonce, unbase64(t, rfc8291Nonce); string(got) != string(want) {
		t.Errorf("RFC 8291 NONCE = %x, want %x", got, want)
	}
}

// TestRFC8291AppendixAEncryptsItsMessage checks the encrypted record RFC 8291
// §5 shows, byte for byte. This is the interop claim of the whole package: the
// body is exactly what the RFC's example produces, so a conforming push
// service's decryption of it is the RFC's own.
func TestRFC8291AppendixAEncryptsItsMessage(t *testing.T) {
	asPrivate, _, uaPublic := rfc8291Keys(t)
	plaintext := unbase64(t, rfc8291Plaintext)

	body, err := Encrypt(asPrivate, uaPublic, unbase64(t, rfc8291AuthSecret), unbase64(t, rfc8291Salt), plaintext)
	if err != nil {
		t.Fatalf("encrypt the RFC 8291 example: %v", err)
	}

	// The header is the salt, the record size and the keyid, which Appendix A
	// prints on its own: checking it apart from the body says whether a
	// mismatch is framing or encryption.
	const headerLen = 16 + 4 + 1 + 65
	if len(body) < headerLen {
		t.Fatalf("the body is %d octets, shorter than its %d-octet header", len(body), headerLen)
	}
	if got, want := body[:headerLen], unbase64(t, rfc8291Header); string(got) != string(want) {
		t.Errorf("RFC 8291 header = %x, want %x", got, want)
	}
	if got, want := body[headerLen:], unbase64(t, rfc8291Ciphertext); string(got) != string(want) {
		t.Errorf("RFC 8291 ciphertext = %x, want %x", got, want)
	}
	// And the whole record, which is what actually goes on the wire.
	if got, want := body, unbase64(t, rfc8291WholeRecord); string(got) != string(want) {
		t.Errorf("RFC 8291 record = %x, want %x\n got %q\nwant %q",
			got, want, base64.RawURLEncoding.EncodeToString(got), base64.RawURLEncoding.EncodeToString(want))
	}
}

// TestEncryptRefusesBadInputs covers the inputs a subscription can carry that
// must never reach a key schedule: an off-curve point, a wrong-sized secret,
// and a payload that would need a second record.
func TestEncryptRefusesBadInputs(t *testing.T) {
	asPrivate, _, uaPublic := rfc8291Keys(t)
	authSecret := unbase64(t, rfc8291AuthSecret)
	salt := unbase64(t, rfc8291Salt)

	// The identity element and a point with a corrupted coordinate are both
	// not on the curve, and ecdh.NewPublicKey rejects them.
	offCurve := make([]byte, 65)
	offCurve[0] = 0x04
	corrupt := append([]byte(nil), uaPublic...)
	corrupt[64] ^= 0x01

	cases := []struct {
		name      string
		uaPublic  []byte
		auth      []byte
		salt      []byte
		plaintext []byte
		want      error
	}{
		{"short key", uaPublic[:64], authSecret, salt, []byte("hi"), ErrBadSubscriptionKey},
		{"off-curve key", offCurve, authSecret, salt, []byte("hi"), ErrBadSubscriptionKey},
		{"corrupt point", corrupt, authSecret, salt, []byte("hi"), ErrBadSubscriptionKey},
		{"short auth secret", uaPublic, authSecret[:15], salt, []byte("hi"), nil},
		{"short salt", uaPublic, authSecret, salt[:15], []byte("hi"), nil},
		{"payload too large", uaPublic, authSecret, salt, make([]byte, MaxPayload+1), ErrPayloadTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Encrypt(asPrivate, tc.uaPublic, tc.auth, tc.salt, tc.plaintext)
			if err == nil {
				t.Fatalf("Encrypt accepted it")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("Encrypt error = %v, want it to wrap %v", err, tc.want)
			}
		})
	}

	// The largest legal payload still fits: the boundary is MaxPayload, not
	// one octet less.
	if _, err := Encrypt(asPrivate, uaPublic, authSecret, salt, make([]byte, MaxPayload)); err != nil {
		t.Fatalf("Encrypt refused a MaxPayload-octet payload: %v", err)
	}
}

// TestEncryptRoundTripsAnEmptyPayload covers the smallest message: an empty
// plaintext still carries its padding delimiter, so the body is the header and
// one ciphertext block.
func TestEncryptRoundTripsAnEmptyPayload(t *testing.T) {
	asPrivate, _, uaPublic := rfc8291Keys(t)
	body, err := Encrypt(asPrivate, uaPublic, unbase64(t, rfc8291AuthSecret), unbase64(t, rfc8291Salt), nil)
	if err != nil {
		t.Fatalf("Encrypt(empty): %v", err)
	}
	const headerLen = 16 + 4 + 1 + 65
	if want := headerLen + 1 + 16; len(body) != want {
		t.Fatalf("an empty message's body is %d octets, want %d (header, delimiter and tag)", len(body), want)
	}
}
