package webapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TelegramUser represents user data from initData
type TelegramUser struct {
	ID           int64  `json:"id"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	Username     string `json:"username"`
	LanguageCode string `json:"language_code"`
	IsPremium    bool   `json:"is_premium"`
}

// InitData represents parsed Telegram WebApp initData
type InitData struct {
	User      *TelegramUser `json:"user"`
	AuthDate  int64         `json:"auth_date"`
	Hash      string        `json:"hash"`
	QueryID   string        `json:"query_id"`
	StartParam string       `json:"start_param"`
}

// ValidateInitData validates Telegram WebApp initData
// Returns parsed InitData if valid, error otherwise
func ValidateInitData(initDataStr, botToken string, maxAge time.Duration) (*InitData, error) {
	if initDataStr == "" {
		return nil, fmt.Errorf("initData is empty")
	}

	// Parse query string
	values, err := url.ParseQuery(initDataStr)
	if err != nil {
		return nil, fmt.Errorf("failed to parse initData: %w", err)
	}

	// Extract hash
	hash := values.Get("hash")
	if hash == "" {
		return nil, fmt.Errorf("hash is missing")
	}

	// Remove hash from values for verification
	values.Del("hash")

	// Create data-check-string (sorted key=value pairs)
	var pairs []string
	for key := range values {
		pairs = append(pairs, fmt.Sprintf("%s=%s", key, values.Get(key)))
	}
	sort.Strings(pairs)
	dataCheckString := strings.Join(pairs, "\n")

	// Calculate secret key: HMAC-SHA256(bot_token, "WebAppData")
	secretKeyHMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretKeyHMAC.Write([]byte(botToken))
	secretKey := secretKeyHMAC.Sum(nil)

	// Calculate hash: HMAC-SHA256(data_check_string, secret_key)
	hashHMAC := hmac.New(sha256.New, secretKey)
	hashHMAC.Write([]byte(dataCheckString))
	calculatedHash := hex.EncodeToString(hashHMAC.Sum(nil))

	// Compare hashes
	if !hmac.Equal([]byte(calculatedHash), []byte(hash)) {
		return nil, fmt.Errorf("invalid hash")
	}

	// Parse auth_date and check expiry
	authDateStr := values.Get("auth_date")
	authDate, err := strconv.ParseInt(authDateStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid auth_date")
	}

	if time.Since(time.Unix(authDate, 0)) > maxAge {
		return nil, fmt.Errorf("initData expired")
	}

	// Parse user data
	initData := &InitData{
		AuthDate:   authDate,
		Hash:       hash,
		QueryID:    values.Get("query_id"),
		StartParam: values.Get("start_param"),
	}

	userStr := values.Get("user")
	if userStr != "" {
		var user TelegramUser
		if err := json.Unmarshal([]byte(userStr), &user); err != nil {
			return nil, fmt.Errorf("failed to parse user: %w", err)
		}
		initData.User = &user
	}

	if initData.User == nil {
		return nil, fmt.Errorf("user is missing")
	}

	return initData, nil
}
