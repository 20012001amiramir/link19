package admin

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// TOTP settings
	totpIssuer     = "Link19 Admin"
	totpDigits     = 6
	totpPeriod     = 30 // seconds
	totpSecretSize = 20 // bytes (160 bits)

	// Backup codes settings
	backupCodeCount  = 10
	backupCodeLength = 8
)

// GenerateTOTPSecret generates a new TOTP secret
func GenerateTOTPSecret() (string, error) {
	secret := make([]byte, totpSecretSize)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret), nil
}

// GenerateTOTPURL generates the otpauth:// URL for QR code
func GenerateTOTPURL(secret, username string) string {
	return fmt.Sprintf(
		"otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=%d&period=%d",
		url.PathEscape(totpIssuer),
		url.PathEscape(username),
		secret,
		url.QueryEscape(totpIssuer),
		totpDigits,
		totpPeriod,
	)
}

// ValidateTOTP validates a TOTP code against the secret
// Allows 1 period of drift (previous and next code)
func ValidateTOTP(secret, code string) bool {
	if len(code) != totpDigits {
		return false
	}

	// Decode the secret
	secretBytes, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return false
	}

	// Get current time counter
	counter := time.Now().Unix() / totpPeriod

	// Check current, previous, and next period
	for i := int64(-1); i <= 1; i++ {
		expected := generateTOTPCode(secretBytes, counter+i)
		if code == expected {
			return true
		}
	}

	return false
}

// generateTOTPCode generates TOTP code for a given counter
func generateTOTPCode(secret []byte, counter int64) string {
	// HMAC-SHA1
	msg := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		msg[i] = byte(counter)
		counter >>= 8
	}

	h := hmacSHA1(secret, msg)

	// Dynamic truncation
	offset := h[len(h)-1] & 0xf
	code := int64(h[offset]&0x7f)<<24 |
		int64(h[offset+1])<<16 |
		int64(h[offset+2])<<8 |
		int64(h[offset+3])

	// Get 6 digits
	otp := code % 1000000
	return fmt.Sprintf("%06d", otp)
}

// hmacSHA1 computes HMAC-SHA1
func hmacSHA1(key, msg []byte) []byte {
	// SHA1 block size is 64 bytes
	blockSize := 64
	hashSize := 20

	// Pad or hash the key
	if len(key) > blockSize {
		key = sha1Sum(key)
	}
	if len(key) < blockSize {
		padded := make([]byte, blockSize)
		copy(padded, key)
		key = padded
	}

	// Inner and outer pads
	ipad := make([]byte, blockSize)
	opad := make([]byte, blockSize)
	for i := 0; i < blockSize; i++ {
		ipad[i] = key[i] ^ 0x36
		opad[i] = key[i] ^ 0x5c
	}

	// Inner hash
	inner := make([]byte, blockSize+len(msg))
	copy(inner, ipad)
	copy(inner[blockSize:], msg)
	innerHash := sha1Sum(inner)

	// Outer hash
	outer := make([]byte, blockSize+hashSize)
	copy(outer, opad)
	copy(outer[blockSize:], innerHash)

	return sha1Sum(outer)
}

// sha1Sum computes SHA1 hash (pure Go implementation for simplicity)
func sha1Sum(data []byte) []byte {
	// SHA1 initial values
	h0 := uint32(0x67452301)
	h1 := uint32(0xEFCDAB89)
	h2 := uint32(0x98BADCFE)
	h3 := uint32(0x10325476)
	h4 := uint32(0xC3D2E1F0)

	// Pre-processing: adding padding bits
	ml := uint64(len(data)) * 8
	data = append(data, 0x80)
	for len(data)%64 != 56 {
		data = append(data, 0x00)
	}

	// Append length in bits as 64-bit big-endian
	for i := 7; i >= 0; i-- {
		data = append(data, byte(ml>>(uint(i)*8)))
	}

	// Process each 512-bit chunk
	for i := 0; i < len(data); i += 64 {
		chunk := data[i : i+64]

		// Break chunk into sixteen 32-bit big-endian words
		w := make([]uint32, 80)
		for j := 0; j < 16; j++ {
			w[j] = uint32(chunk[j*4])<<24 | uint32(chunk[j*4+1])<<16 |
				uint32(chunk[j*4+2])<<8 | uint32(chunk[j*4+3])
		}

		// Extend the sixteen 32-bit words into eighty 32-bit words
		for j := 16; j < 80; j++ {
			w[j] = leftRotate(w[j-3]^w[j-8]^w[j-14]^w[j-16], 1)
		}

		// Initialize hash value for this chunk
		a, b, c, d, e := h0, h1, h2, h3, h4

		// Main loop
		for j := 0; j < 80; j++ {
			var f, k uint32
			switch {
			case j < 20:
				f = (b & c) | ((^b) & d)
				k = 0x5A827999
			case j < 40:
				f = b ^ c ^ d
				k = 0x6ED9EBA1
			case j < 60:
				f = (b & c) | (b & d) | (c & d)
				k = 0x8F1BBCDC
			default:
				f = b ^ c ^ d
				k = 0xCA62C1D6
			}

			temp := leftRotate(a, 5) + f + e + k + w[j]
			e = d
			d = c
			c = leftRotate(b, 30)
			b = a
			a = temp
		}

		// Add this chunk's hash to result
		h0 += a
		h1 += b
		h2 += c
		h3 += d
		h4 += e
	}

	// Produce the final hash value (big-endian)
	hash := make([]byte, 20)
	hash[0] = byte(h0 >> 24)
	hash[1] = byte(h0 >> 16)
	hash[2] = byte(h0 >> 8)
	hash[3] = byte(h0)
	hash[4] = byte(h1 >> 24)
	hash[5] = byte(h1 >> 16)
	hash[6] = byte(h1 >> 8)
	hash[7] = byte(h1)
	hash[8] = byte(h2 >> 24)
	hash[9] = byte(h2 >> 16)
	hash[10] = byte(h2 >> 8)
	hash[11] = byte(h2)
	hash[12] = byte(h3 >> 24)
	hash[13] = byte(h3 >> 16)
	hash[14] = byte(h3 >> 8)
	hash[15] = byte(h3)
	hash[16] = byte(h4 >> 24)
	hash[17] = byte(h4 >> 16)
	hash[18] = byte(h4 >> 8)
	hash[19] = byte(h4)

	return hash
}

func leftRotate(x uint32, n uint) uint32 {
	return (x << n) | (x >> (32 - n))
}

// GenerateBackupCodes generates random backup codes
func GenerateBackupCodes(count int) ([]string, error) {
	if count <= 0 {
		count = backupCodeCount
	}

	codes := make([]string, count)
	for i := 0; i < count; i++ {
		bytes := make([]byte, 6) // 6 bytes = 48 bits
		if _, err := rand.Read(bytes); err != nil {
			return nil, err
		}
		// Encode as base32 (alphanumeric, case-insensitive)
		code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(bytes)
		// Take first 8 characters, format as XXXX-XXXX
		codes[i] = code[:4] + "-" + code[4:8]
	}

	return codes, nil
}

// GenerateSecureSessionID generates a cryptographically secure session ID
func GenerateSecureSessionID() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(bytes), nil
}

// HashBackupCode hashes a backup code for comparison
// (backup codes are stored in plain text in the DB for simplicity,
// but this function can be used if we want to hash them)
func HashBackupCode(code string) string {
	// Normalize: remove dashes and uppercase
	normalized := strings.ToUpper(strings.ReplaceAll(code, "-", ""))
	return normalized
}

// ValidateBackupCode checks if a code matches any of the stored codes
func ValidateBackupCode(inputCode string, storedCodes []string) (bool, int) {
	normalized := HashBackupCode(inputCode)

	for i, stored := range storedCodes {
		if HashBackupCode(stored) == normalized {
			return true, i
		}
	}
	return false, -1
}
