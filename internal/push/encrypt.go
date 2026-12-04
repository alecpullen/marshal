package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

// The aes128gcm content coding of RFC 8188, applied to a push message as
// RFC 8291 defines it.
//
// A push message is one record, so the record sequence number is zero and its
// exclusive-OR into the nonce is omitted (RFC 8291 §3.4). The body is one
// aes128gcm record: a header carrying the salt, the record size and the
// application server's ephemeral public key, followed by the AES-GCM
// ciphertext of the plaintext and its padding delimiter.

const (
	// recordSize is the aes128gcm "rs" parameter: the size of one record,
	// including its 1-octet padding delimiter and 16-octet authentication
	// tag. RFC 8291 §4 requires it to exceed plaintext+1+16.
	recordSize = 4096

	// MaxPayload is the most plaintext one push message can carry. RFC 8291
	// §4: a push service need not accept more than 4096 octets of body, and
	// the 86-octet header, the delimiter and the tag leave this much.
	MaxPayload = 4096 - 86 - 1 - 16

	// saltSize and authSecretSize are the sizes RFC 8291 fixes: the salt is
	// 16 octets and the authentication secret is 16 octets.
	saltSize       = 16
	authSecretSize = 16

	// The padding delimiter of the last (here only) record (RFC 8188 §2).
	lastRecordDelimiter = 0x02

	// p256PublicKeySize is the uncompressed form of a P-256 point: the 0x04
	// prefix and 32-octet coordinates.
	p256PublicKeySize = 65
)

var (
	// ErrPayloadTooLarge is a plaintext that does not fit in one push
	// message. The body is never split: RFC 8291 §4 requires a single record.
	ErrPayloadTooLarge = errors.New("push: the payload does not fit in one push message")

	// ErrBadSubscriptionKey is a subscription whose p256dh is not an
	// uncompressed P-256 point. It is refused rather than used, because a
	// point an attacker chose can leak the private key (RFC 8291 §7).
	ErrBadSubscriptionKey = errors.New("push: the subscription's public key is not an uncompressed P-256 point")
)

// Encrypt builds the body of one push message for a subscription: the
// aes128gcm record of RFC 8188 sealing plaintext to uaPublic, with the ECDH
// secret combined with authSecret under salt as RFC 8291 §3.4 specifies.
//
// asPrivate is the application server's ephemeral key exchange key. RFC 8292
// §3.2 requires it to be different from the VAPID signing key, so a caller
// generates a fresh one per message and never reuses the signing key.
func Encrypt(asPrivate *ecdh.PrivateKey, uaPublic, authSecret, salt, plaintext []byte) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, fmt.Errorf("%w: %d octets is more than %d", ErrPayloadTooLarge, len(plaintext), MaxPayload)
	}
	if len(authSecret) != authSecretSize {
		return nil, fmt.Errorf("push: the authentication secret must be %d octets, has %d", authSecretSize, len(authSecret))
	}
	if len(salt) != saltSize {
		return nil, fmt.Errorf("push: the salt must be %d octets, has %d", saltSize, len(salt))
	}
	if len(uaPublic) != p256PublicKeySize {
		return nil, fmt.Errorf("%w: it is %d octets, not %d", ErrBadSubscriptionKey, len(uaPublic), p256PublicKeySize)
	}
	// NewPublicKey checks the point is on the curve, which is the validation
	// RFC 8291 §7 requires before an ECDH exchange.
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSubscriptionKey, err)
	}
	if asPrivate == nil {
		return nil, errors.New("push: the message needs an ephemeral key exchange key")
	}
	ecdhSecret, err := asPrivate.ECDH(ua)
	if err != nil {
		return nil, fmt.Errorf("push: key agreement with the subscription failed: %v", err)
	}
	asPublic := asPrivate.PublicKey().Bytes()

	cek, nonce := deriveKeys(ecdhSecret, uaPublic, asPublic, authSecret, salt)

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, fmt.Errorf("push: content encryption key: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("push: content encryption: %v", err)
	}

	// The plaintext carries the padding delimiter of the final record.
	sealed := make([]byte, 0, len(plaintext)+1+gcm.Overhead())
	padded := append(sealed, plaintext...)
	padded = append(padded, lastRecordDelimiter)
	body := gcm.Seal(sealed, nonce, padded, nil)

	header := make([]byte, 0, saltSize+4+1+len(asPublic)+len(body))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	// The application server's public key is the keyid, in the uncompressed
	// form RFC 8291 §4 requires (it is not valid UTF-8, which RFC 8188 allows
	// not to care about here).
	header = append(header, byte(len(asPublic)))
	header = append(header, asPublic...)
	return append(header, body...), nil
}

// deriveKeys runs the key schedule of RFC 8291 §3.4 and answers the
// content-encryption key and the nonce.
//
//	PRK_key = HMAC-SHA-256(auth_secret, ecdh_secret)
//	key_info = "WebPush: info" || 0x00 || ua_public || as_public
//	IKM = HMAC-SHA-256(PRK_key, key_info || 0x01)
//	PRK = HMAC-SHA-256(salt, IKM)
//	CEK = HMAC-SHA-256(PRK, "Content-Encoding: aes128gcm" || 0x00 || 0x01)[0:16]
//	NONCE = HMAC-SHA-256(PRK, "Content-Encoding: nonce" || 0x00 || 0x01)[0:12]
//
// The two expansions are HKDF-Expand (RFC 5869) with an output length inside
// one block, so each is one HMAC.
func deriveKeys(ecdhSecret, uaPublic, asPublic, authSecret, salt []byte) (cek, nonce []byte) {
	prkKey := hmacSHA256(authSecret, ecdhSecret)

	keyInfo := make([]byte, 0, len("WebPush: info")+1+len(uaPublic)+len(asPublic))
	keyInfo = append(keyInfo, "WebPush: info"...)
	keyInfo = append(keyInfo, 0x00)
	keyInfo = append(keyInfo, uaPublic...)
	keyInfo = append(keyInfo, asPublic...)
	ikm := hmacSHA256(prkKey, append(keyInfo, 0x01))

	prk := hmacSHA256(salt, ikm)
	cek = hmacSHA256(prk, append([]byte("Content-Encoding: aes128gcm\x00"), 0x01))[:16]
	nonce = hmacSHA256(prk, append([]byte("Content-Encoding: nonce\x00"), 0x01))[:12]
	return cek, nonce
}

// hmacSHA256 is HMAC-SHA-256 of msg under key.
func hmacSHA256(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}
