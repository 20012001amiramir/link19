package abuse

import (
	"context"
	"fmt"
	"log"
	"strings"

	"redirectpro/internal/abuse/sources"
)

// Pipeline orchestrates all abuse detection components
type Pipeline struct {
	normalizer  *Normalizer
	listUpdater *sources.ListUpdater
	gsbChecker  GSBChecker // Interface for Google Safe Browsing
}

// GSBChecker interface for Google Safe Browsing integration
// This allows the existing GSB implementation to be plugged in
type GSBChecker interface {
	CheckURL(ctx context.Context, url string) (bool, string, error)
}

// PipelineConfig holds configuration for the abuse pipeline
type PipelineConfig struct {
	PhishTankAPIKey string
	GSBChecker      GSBChecker
}

// CheckResult represents the result of checking a URL
type CheckResult struct {
	Allowed       bool              // Whether the URL is allowed
	Blocked       bool              // Whether the URL should be blocked
	Quarantine    bool              // Whether the URL should be quarantined for review
	Reason        string            // Reason for block/quarantine
	Source        string            // Detection source (gsb, urlhaus, phishtank, etc.)
	RiskScore     int               // Risk score 0-100
	RiskFactors   []string          // List of risk factors
	NormalizedURL string            // Normalized form of the URL
	Warnings      []string          // Non-blocking warnings
	Metadata      map[string]string // Additional metadata
}

// NewPipeline creates a new abuse detection pipeline
func NewPipeline(cfg PipelineConfig) *Pipeline {
	// Create list updater with default config
	updaterCfg := sources.DefaultUpdaterConfig()
	updaterCfg.PhishTankAPIKey = cfg.PhishTankAPIKey
	updaterCfg.OnUpdate = func(source string, updated bool, err error) {
		if err != nil {
			log.Printf("[AbusePipeline] %s update error: %v", source, err)
		} else if updated {
			log.Printf("[AbusePipeline] %s updated successfully", source)
		}
	}

	return &Pipeline{
		normalizer:  NewNormalizer(),
		listUpdater: sources.NewListUpdater(updaterCfg),
		gsbChecker:  cfg.GSBChecker,
	}
}

// Start initializes the pipeline and starts background updates
func (p *Pipeline) Start() error {
	log.Println("[AbusePipeline] Starting...")
	return p.listUpdater.Start()
}

// Stop gracefully stops the pipeline
func (p *Pipeline) Stop() {
	log.Println("[AbusePipeline] Stopping...")
	p.listUpdater.Stop()
}

// CheckURL performs comprehensive URL checking
// This is the main entry point for checking URLs during link creation
func (p *Pipeline) CheckURL(ctx context.Context, rawURL string) (*CheckResult, error) {
	result := &CheckResult{
		RiskFactors: []string{},
		Warnings:    []string{},
		Metadata:    make(map[string]string),
	}

	// 0. Check source health (fail-open behavior)
	// If sources are stale, we warn but don't block based on missing data
	sourcesStale := p.listUpdater.IsAnySourceStale()
	if sourcesStale {
		staleSources := p.listUpdater.GetStaleSourceNames()
		result.Warnings = append(result.Warnings, "reputation_sources_stale")
		result.RiskScore += 20 // Elevated risk due to incomplete data
		result.Metadata["stale_sources"] = strings.Join(staleSources, ",")
		log.Printf("[AbusePipeline] WARN: sources stale (%s), applying fail-open policy for URL: %s",
			strings.Join(staleSources, ","), rawURL)
	}

	// 1. Normalize URL
	normalized, err := p.normalizer.Normalize(rawURL)
	if err != nil {
		return &CheckResult{
			Blocked: true,
			Reason:  fmt.Sprintf("URL normalization failed: %v", err),
			Source:  "normalizer",
		}, nil
	}

	result.NormalizedURL = normalized.Normalized
	result.Warnings = append(result.Warnings, normalized.Warnings...)
	result.RiskFactors = append(result.RiskFactors, normalized.RiskIndicators...)

	// Add risk score for IDN domains
	if normalized.IsIDN {
		result.RiskScore += 20
		result.RiskFactors = append(result.RiskFactors, "internationalized_domain")
		result.Metadata["punycode"] = normalized.HostPunycode
	}

	// 2. Check against local blocklists
	// Note: If sources are stale, we still check but the data might be outdated
	listResult := p.listUpdater.CheckURL(result.NormalizedURL)
	if listResult.Blocked {
		return &CheckResult{
			Blocked:       true,
			Reason:        listResult.Reason,
			Source:        listResult.Source,
			NormalizedURL: result.NormalizedURL,
			Metadata: map[string]string{
				"threat": listResult.Threat,
				"target": listResult.Target,
			},
		}, nil
	}

	// 3. Check domain reputation
	domainResult := p.listUpdater.CheckDomain(normalized.Host)
	if domainResult.Blocked {
		return &CheckResult{
			Blocked:       true,
			Reason:        domainResult.Reason,
			Source:        "domain_reputation",
			NormalizedURL: result.NormalizedURL,
		}, nil
	}

	// Add domain risk to score
	result.RiskScore += int(domainResult.RiskScore)
	if domainResult.MalwareURLs > 0 {
		result.RiskFactors = append(result.RiskFactors, fmt.Sprintf("domain_has_%d_malware_urls", domainResult.MalwareURLs))
	}
	if domainResult.PhishingURLs > 0 {
		result.RiskFactors = append(result.RiskFactors, fmt.Sprintf("domain_has_%d_phishing_urls", domainResult.PhishingURLs))
	}

	// 4. Check Google Safe Browsing (if available)
	if p.gsbChecker != nil {
		isMalicious, threatType, err := p.gsbChecker.CheckURL(ctx, result.NormalizedURL)
		if err != nil {
			// Log but don't block on GSB errors
			log.Printf("[AbusePipeline] GSB check error: %v", err)
			result.Warnings = append(result.Warnings, "gsb_check_failed")
		} else if isMalicious {
			return &CheckResult{
				Blocked:       true,
				Reason:        "google_safe_browsing_threat",
				Source:        "gsb",
				NormalizedURL: result.NormalizedURL,
				Metadata: map[string]string{
					"threat_type": threatType,
				},
			}, nil
		}
	}

	// 5. Check for suspicious TLDs
	suspiciousTLDs := []string{".tk", ".ml", ".ga", ".cf", ".gq", ".xyz", ".top", ".work", ".click", ".loan", ".win"}
	for _, tld := range suspiciousTLDs {
		if strings.HasSuffix(normalized.Host, tld) {
			result.RiskScore += 15
			result.RiskFactors = append(result.RiskFactors, "suspicious_tld")
			break
		}
	}

	// 6. Check for IP address as host
	if p.isIPAddress(normalized.Host) {
		result.RiskScore += 25
		result.RiskFactors = append(result.RiskFactors, "ip_address_host")
	}

	// 7. Determine final verdict based on risk score
	if result.RiskScore >= 80 {
		result.Blocked = true
		result.Reason = "high_risk_score"
		result.Source = "risk_scorer"
	} else if result.RiskScore >= 50 {
		result.Quarantine = true
		result.Reason = "moderate_risk_score"
		result.Source = "risk_scorer"
	} else {
		result.Allowed = true
	}

	return result, nil
}

// isIPAddress checks if host is an IP address
func (p *Pipeline) isIPAddress(host string) bool {
	// Simple check for IPv4
	parts := strings.Split(host, ".")
	if len(parts) == 4 {
		allNumeric := true
		for _, part := range parts {
			for _, c := range part {
				if c < '0' || c > '9' {
					allNumeric = false
					break
				}
			}
			if !allNumeric {
				break
			}
		}
		if allNumeric {
			return true
		}
	}

	// IPv6 (enclosed in brackets)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return true
	}

	return false
}

// NormalizeURL normalizes a URL without full checking
// Use this for quick normalization when full checks aren't needed
func (p *Pipeline) NormalizeURL(rawURL string) (*NormalizationResult, error) {
	return p.normalizer.Normalize(rawURL)
}

// GetNormalizer returns the URL normalizer
func (p *Pipeline) GetNormalizer() *Normalizer {
	return p.normalizer
}

// GetListUpdater returns the list updater for status checks
func (p *Pipeline) GetListUpdater() *sources.ListUpdater {
	return p.listUpdater
}

// GetStatus returns the current status of all abuse detection components
func (p *Pipeline) GetStatus() map[string]interface{} {
	status := make(map[string]interface{})

	// Get list updater status
	listStatus := p.listUpdater.GetStatus()
	status["sources"] = listStatus

	// Overall health check
	healthy := true
	for _, src := range listStatus {
		if !src.Healthy {
			healthy = false
			break
		}
	}
	status["healthy"] = healthy

	return status
}
