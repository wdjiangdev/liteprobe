package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP (RFC 6238): HMAC-SHA1, 30-second steps, 6 digits — what every
// authenticator app expects. Hand-written to avoid a dependency.

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit base32 secret.
func NewTOTPSecret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return b32.EncodeToString(b)
}

// TOTPCode computes the code for a counter (unix/30).
func TOTPCode(secret string, counter int64) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.ReplaceAll(secret, " ", "")))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	h := m.Sum(nil)
	off := h[len(h)-1] & 0x0f
	v := binary.BigEndian.Uint32(h[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1000000), nil
}

// VerifyTOTP accepts the code for the current step ±1 whose counter is newer
// than lastUsed (no replay). Returns the matched counter.
func VerifyTOTP(secret, code string, now time.Time, lastUsed int64) (int64, bool) {
	code = strings.TrimSpace(strings.ReplaceAll(code, " ", ""))
	if len(code) != 6 {
		return 0, false
	}
	c := now.Unix() / 30
	for _, d := range []int64{0, -1, 1} {
		ctr := c + d
		if ctr <= lastUsed {
			continue
		}
		if want, err := TOTPCode(secret, ctr); err == nil && hmac.Equal([]byte(want), []byte(code)) {
			return ctr, true
		}
	}
	return 0, false
}

// TOTPURI builds the otpauth:// URI encoded in the QR code.
func TOTPURI(secret, issuer, account string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// NewBackupCodes returns n plain codes (xxxx-xxxx) and their sha256 hashes.
func NewBackupCodes(n int) (plain, hashed []string) {
	const alpha = "abcdefghjkmnpqrstuvwxyz23456789"
	for i := 0; i < n; i++ {
		b := make([]byte, 8)
		rand.Read(b)
		for j := range b {
			b[j] = alpha[int(b[j])%len(alpha)]
		}
		c := string(b[:4]) + "-" + string(b[4:])
		plain = append(plain, c)
		hashed = append(hashed, hashCode(c))
	}
	return
}

func hashCode(c string) string {
	c = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(c, " ", "")))
	if len(c) == 8 {
		c = c[:4] + "-" + c[4:]
	}
	h := sha256.Sum256([]byte("lp-backup:" + c))
	return hex.EncodeToString(h[:])
}
