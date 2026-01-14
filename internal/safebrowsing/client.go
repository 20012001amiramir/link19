package safebrowsing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	safeBrowsingAPIURL = "https://safebrowsing.googleapis.com/v4/threatMatches:find"

	ThreatTypeMalware            = "MALWARE"
	ThreatTypeSocialEngineering  = "SOCIAL_ENGINEERING"
	ThreatTypeUnwantedSoftware   = "UNWANTED_SOFTWARE"
	ThreatTypePotentiallyHarmful = "POTENTIALLY_HARMFUL_APPLICATION"
)

type Client struct {
	apiKey     string
	httpClient *http.Client
}

type SafeBrowsingRequest struct {
	Client struct {
		ClientID      string `json:"clientId"`
		ClientVersion string `json:"clientVersion"`
	} `json:"client"`
	ThreatInfo struct {
		ThreatTypes      []string      `json:"threatTypes"`
		PlatformTypes    []string      `json:"platformTypes"`
		ThreatEntryTypes []string      `json:"threatEntryTypes"`
		ThreatEntries    []ThreatEntry `json:"threatEntries"`
	} `json:"threatInfo"`
}

type ThreatEntry struct {
	URL string `json:"url"`
}

type SafeBrowsingResponse struct {
	Matches []ThreatMatch `json:"matches"`
}

type ThreatMatch struct {
	ThreatType      string      `json:"threatType"`
	PlatformType    string      `json:"platformType"`
	Threat          ThreatEntry `json:"threat"`
	ThreatEntryType string      `json:"threatEntryType"`
}

// NewClient creates Safe Browsing API client
func NewClient(apiKey string) *Client {
	return &Client{
		apiKey: apiKey,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

// CheckURL checks if URL is safe
func (c *Client) CheckURL(url string) (bool, string, error) {
	if c.apiKey == "" {
		// Если ключ не настроен - пропускаем проверку
		return true, "", nil
	}

	reqBody := SafeBrowsingRequest{}
	reqBody.Client.ClientID = "link19"
	reqBody.Client.ClientVersion = "1.0.0"

	reqBody.ThreatInfo.ThreatTypes = []string{
		ThreatTypeMalware,
		ThreatTypeSocialEngineering,
		ThreatTypeUnwantedSoftware,
	}
	reqBody.ThreatInfo.PlatformTypes = []string{"ANY_PLATFORM"}
	reqBody.ThreatInfo.ThreatEntryTypes = []string{"URL"}
	reqBody.ThreatInfo.ThreatEntries = []ThreatEntry{{URL: url}}

	jsonData, _ := json.Marshal(reqBody)

	apiURL := fmt.Sprintf("%s?key=%s", safeBrowsingAPIURL, c.apiKey)
	resp, err := c.httpClient.Post(apiURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return false, "", fmt.Errorf("safe browsing API error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Errorf("safe browsing API returned %d", resp.StatusCode)
	}

	var result SafeBrowsingResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false, "", fmt.Errorf("failed to parse response: %w", err)
	}

	// Если найдены угрозы
	if len(result.Matches) > 0 {
		threat := result.Matches[0].ThreatType
		return false, threat, nil
	}

	// URL безопасен
	return true, "", nil
}
