package abuse

/*
Integration Example for Link19 Anti-Abuse System

This file demonstrates how to integrate the abuse protection pipeline
into the existing Link19 application.

STEP 1: Initialize the Pipeline
================================

In your main.go or app initialization:

```go
import (
    "redirectpro/internal/abuse"
    "redirectpro/internal/abuse/sources"
    "redirectpro/internal/security"
    "github.com/redis/go-redis/v9"
)

func initAbusePipeline(cfg *config.Config, redisClient *redis.Client) (*abuse.Pipeline, *abuse.Middleware, error) {
    // Create GSB adapter if you have existing GSB integration
    gsbAdapter := &GSBAdapter{client: safebrowsing.NewClient(cfg.SafeBrowsingAPIKey)}

    // Create the abuse pipeline
    pipeline := abuse.NewPipeline(abuse.PipelineConfig{
        PhishTankAPIKey: cfg.PhishTankAPIKey, // Optional
        GSBChecker:      gsbAdapter,
    })

    // Start the pipeline (loads blocklists in background)
    if err := pipeline.Start(); err != nil {
        return nil, nil, err
    }

    // Create Turnstile verifier (optional but recommended)
    var turnstile *security.TurnstileVerifier
    if cfg.TurnstileSecretKey != "" {
        turnstile = security.NewTurnstileVerifier(cfg.TurnstileSecretKey)
    }

    // Create nonce manager (optional but recommended)
    var nonceManager *security.NonceManager
    if cfg.NonceSecretKey != "" {
        nonceManager = security.NewNonceManager(security.NonceConfig{
            SecretKey: cfg.NonceSecretKey,
        }, redisClient)
    }

    // Create middleware
    middleware := abuse.NewMiddleware(abuse.MiddlewareConfig{
        Pipeline:          pipeline,
        TurnstileVerifier: turnstile,
        NonceManager:      nonceManager,
    })

    return pipeline, middleware, nil
}

// GSBAdapter adapts your existing Safe Browsing client to the GSBChecker interface
type GSBAdapter struct {
    client *safebrowsing.Client
}

func (a *GSBAdapter) CheckURL(ctx context.Context, url string) (bool, string, error) {
    return a.client.CheckURL(url)
}
```


STEP 2: Wire Up Routes
======================

In your router setup:

```go
func setupRoutes(router *mux.Router, handler *Handler, abuseMiddleware *abuse.Middleware) {
    // Public API with Turnstile + Nonce protection
    publicAPI := router.PathPrefix("/api").Subrouter()
    publicAPI.HandleFunc("/nonce", abuseMiddleware.NonceEndpoint).Methods("GET")
    publicAPI.Handle("/shorten",
        abuseMiddleware.RequireTurnstile(
            abuseMiddleware.RequireNonce(
                abuseMiddleware.CheckURL(
                    http.HandlerFunc(handler.CreatePublicShortLink),
                ),
            ),
        ),
    ).Methods("POST")

    // Internal API (protected by API key)
    internalAPI := router.PathPrefix("/internal").Subrouter()
    internalAPI.Handle("/shorten",
        abuseMiddleware.CheckURL(
            http.HandlerFunc(handler.CreateShortLink),
        ),
    ).Methods("POST")

    // Abuse status endpoint (admin only)
    router.HandleFunc("/admin/abuse/status", abuseMiddleware.StatusEndpoint).Methods("GET")
}
```


STEP 3: Modify Handler to Use Warning Page
==========================================

In your redirect handler, check link state and show warning page:

```go
func (h *Handler) Redirect(w http.ResponseWriter, r *http.Request) {
    // ... existing code to get link ...

    // Check link state (added by abuse system)
    switch link.State {
    case "blocked":
        h.warningRenderer.Render(w, redirect.WarningData{
            ShortCode:    link.ShortCode,
            TargetDomain: extractDomain(link.LongURL),
            Reason:       redirect.WarningBlocked,
            ReasonText:   link.QuarantineReason,
            CanAppeal:    link.UserID > 0,
            AppealURL:    fmt.Sprintf("https://t.me/%s?start=appeal_%s", h.config.BotUsername, link.ShortCode),
            HomeURL:      "https://link19.ru",
        })
        return

    case "quarantined":
        h.warningRenderer.Render(w, redirect.WarningData{
            ShortCode:    link.ShortCode,
            TargetDomain: extractDomain(link.LongURL),
            Reason:       redirect.WarningQuarantined,
            CanAppeal:    link.UserID > 0,
            AppealURL:    fmt.Sprintf("https://t.me/%s?start=appeal_%s", h.config.BotUsername, link.ShortCode),
            HomeURL:      "https://link19.ru",
        })
        return

    case "expired":
        h.warningRenderer.Render(w, redirect.WarningData{
            ShortCode:  link.ShortCode,
            Reason:     redirect.WarningExpired,
            HomeURL:    "https://link19.ru",
        })
        return
    }

    // ... continue with normal redirect ...
}
```


STEP 4: Environment Variables
=============================

Add to your .env file:

```
# Turnstile (Cloudflare CAPTCHA)
TURNSTILE_SITE_KEY=your_site_key_here
TURNSTILE_SECRET_KEY=your_secret_key_here

# HMAC Nonce
NONCE_SECRET_KEY=your_random_secret_here

# PhishTank (optional, for higher rate limits)
PHISHTANK_API_KEY=your_api_key_here
```


STEP 5: Database Migration
==========================

Run the migration:
```bash
psql -d link19 -f migrations/005_abuse_protection.sql
```


STEP 6: Frontend Integration
============================

For the public shorten form with Turnstile:

```html
<!DOCTYPE html>
<html>
<head>
    <script src="https://challenges.cloudflare.com/turnstile/v0/api.js" async defer></script>
</head>
<body>
    <form id="shortenForm">
        <input type="url" name="url" placeholder="Enter URL to shorten" required>

        <!-- Turnstile widget -->
        <div class="cf-turnstile"
             data-sitekey="YOUR_SITE_KEY"
             data-callback="onTurnstileSuccess">
        </div>

        <button type="submit" disabled>Shorten</button>
    </form>

    <script>
    let turnstileToken = '';
    let nonce = null;
    let clientSecret = '';

    function onTurnstileSuccess(token) {
        turnstileToken = token;
        document.querySelector('button[type="submit"]').disabled = false;
    }

    // Get nonce on page load
    async function getNonce() {
        const response = await fetch('/api/nonce');
        const data = await response.json();
        nonce = data.nonce;
        clientSecret = data.client_secret || '';
    }

    // Compute HMAC signature
    async function computeSignature(nonce, payload, secret) {
        const encoder = new TextEncoder();
        const key = await crypto.subtle.importKey(
            'raw',
            encoder.encode(secret),
            { name: 'HMAC', hash: 'SHA-256' },
            false,
            ['sign']
        );
        const signature = await crypto.subtle.sign(
            'HMAC',
            key,
            encoder.encode(nonce + payload)
        );
        return Array.from(new Uint8Array(signature))
            .map(b => b.toString(16).padStart(2, '0'))
            .join('');
    }

    document.getElementById('shortenForm').addEventListener('submit', async (e) => {
        e.preventDefault();

        const url = document.querySelector('input[name="url"]').value;

        // Compute signature
        const signature = await computeSignature(nonce, url, clientSecret);

        const response = await fetch('/api/shorten', {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'CF-Turnstile-Response': turnstileToken,
                'X-Link19-Nonce': nonce,
                'X-Link19-Signature': signature,
            },
            body: JSON.stringify({ url })
        });

        if (response.ok) {
            const data = await response.json();
            alert('Short URL: ' + data.short_url);
        } else {
            const error = await response.text();
            alert('Error: ' + error);
        }

        // Get new nonce for next request
        await getNonce();
    });

    // Initialize
    getNonce();
    </script>
</body>
</html>
```


STEP 7: Graceful Shutdown
=========================

In your main.go:

```go
func main() {
    // ... setup code ...

    pipeline, middleware, err := initAbusePipeline(cfg, redisClient)
    if err != nil {
        log.Fatal(err)
    }

    // Setup graceful shutdown
    sigChan := make(chan os.Signal, 1)
    signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

    go func() {
        <-sigChan
        log.Println("Shutting down...")

        // Stop the abuse pipeline (waits for background jobs)
        pipeline.Stop()

        // ... other shutdown code ...

        os.Exit(0)
    }()

    // ... start server ...
}
```

*/
