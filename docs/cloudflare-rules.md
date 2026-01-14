# Cloudflare Configuration for Link19 Anti-Abuse

This document contains the exact Cloudflare rules to configure for Link19 protection.

## Rate Limiting Rules (3 free rules)

### Rule 1: Shorten API Rate Limit

**Name:** Shorten API Rate Limit

**Expression:**
```
(http.request.uri.path eq "/shorten" or http.request.uri.path eq "/api/shorten")
```

**Characteristics:** IP

**Rate:** 10 requests per minute

**Action:** Block (429)

**Duration:** 60 seconds

---

### Rule 2: Redirect Endpoint Rate Limit

**Name:** Redirect Burst Protection

**Expression:**
```
(http.request.uri.path matches "^/[A-Za-z0-9_-]{4,20}$")
```

**Characteristics:** IP

**Rate:** 60 requests per minute

**Action:** Managed Challenge

**Duration:** 60 seconds

---

### Rule 3: 404 Enumeration Protection

**Name:** Alias Enumeration Protection

**Expression:**
```
(http.response.code eq 404)
```

**Characteristics:** IP

**Rate:** 20 requests per minute

**Action:** Managed Challenge

**Duration:** 300 seconds (5 minutes)

---

## WAF Custom Rules (5 free rules)

### Rule 1: Block Bad User-Agents

**Name:** Block Automation Tools

**Expression:**
```
(http.user_agent contains "curl") or
(http.user_agent contains "wget") or
(http.user_agent contains "python-requests") or
(http.user_agent contains "Go-http-client") or
(http.user_agent contains "libwww") or
(http.user_agent contains "Scrapy") or
(http.user_agent contains "Apache-HttpClient") or
(len(http.user_agent) eq 0)
```

**Action:** Block

---

### Rule 2: Challenge Datacenter Traffic on Shorten

**Name:** Challenge Datacenter IPs

**Expression:**
```
(http.request.uri.path eq "/shorten" or http.request.uri.path eq "/api/shorten") and
(ip.geoip.asnum in {14618 16509 15169 8075 14061 63949 20473 24940 13335 396982})
```

**ASN Numbers explained:**
- 14618: Amazon AWS
- 16509: Amazon AWS
- 15169: Google Cloud
- 8075: Microsoft Azure
- 14061: DigitalOcean
- 63949: Linode
- 20473: Vultr
- 24940: Hetzner
- 13335: Cloudflare
- 396982: Google Cloud

**Action:** Managed Challenge

---

### Rule 3: Block Suspicious Query Params

**Name:** Block Injection Attempts

**Expression:**
```
(http.request.uri.query contains "%0d") or
(http.request.uri.query contains "%0a") or
(http.request.uri.query contains "%0D") or
(http.request.uri.query contains "%0A") or
(lower(http.request.uri) contains "javascript:") or
(lower(http.request.uri) contains "data:text") or
(lower(http.request.uri) contains "vbscript:")
```

**Action:** Block

---

### Rule 4: Challenge High-Risk Countries on API

**Name:** Challenge High-Risk Geo on API

**Expression:**
```
(http.request.uri.path eq "/shorten" or http.request.uri.path eq "/api/shorten") and
(ip.geoip.country in {"NG" "PK" "BD" "VN" "ID" "PH"})
```

**Countries:**
- NG: Nigeria
- PK: Pakistan
- BD: Bangladesh
- VN: Vietnam
- ID: Indonesia
- PH: Philippines

**Action:** Managed Challenge

---

### Rule 5: Protect Admin Panel

**Name:** Admin Panel Protection

**Expression:**
```
(http.request.uri.path contains "/admin")
```

**Action:** Managed Challenge

---

### Rule 6: Sequential Alias Patterns (Optional - requires paid plan)

**Name:** Sequential Alias Detection

This rule detects potential enumeration attempts by blocking sequential or patterned alias requests.

**Note:** This requires 6+ custom rules (paid plan). If using free plan, rely on Rate Limiting Rule 3 (404 Enumeration Protection) instead.

**Expression:**
```
(http.request.uri.path matches "^/[a-zA-Z]{1}[0-9]{3,}$") or
(http.request.uri.path matches "^/test[0-9]+$") or
(http.request.uri.path matches "^/[0-9]{4,}$")
```

**Action:** Block

**Purpose:** Blocks obvious enumeration patterns like `/a001`, `/a002`, `/test123`, `/1234567`

---

## Additional Rate Limiting (Recommended for Enumeration Protection)

If you hit the free plan limit, consider these alternatives using Workers or existing rules:

### Backend-Side Detection

The application should log and alert on enumeration patterns:
- Multiple 404s from same IP in short time
- Sequential access patterns
- Accessing many different codes from same IP

### Cloudflare Workers Alternative

For advanced protection without using WAF slots:
```javascript
// Worker script for enumeration detection
addEventListener('fetch', event => {
  // Track 404s per IP
  // Challenge after threshold
})
```

---

## Page Rules (3 free rules)

### Rule 1: No Cache for Redirects

**URL Pattern:** `*link19.ru/[A-Za-z0-9]*`

**Settings:**
- Cache Level: Bypass
- Security Level: Medium

---

### Rule 2: Cache Static Assets

**URL Pattern:** `*link19.ru/static/*`

**Settings:**
- Cache Level: Cache Everything
- Edge Cache TTL: 1 month
- Browser Cache TTL: 1 week

---

### Rule 3: High Security for API

**URL Pattern:** `*link19.ru/api/*`

**Settings:**
- Security Level: High
- Browser Integrity Check: On

---

## Turnstile Configuration

### Site Setup

1. Go to Cloudflare Dashboard > Turnstile
2. Create a new site widget
3. **Widget Mode:** Managed (recommended) or Invisible
4. **Domains:** link19.ru
5. Save and copy:
   - Site Key (for frontend)
   - Secret Key (for backend verification)

### Environment Variables

Add to your `.env` file:
```
TURNSTILE_SITE_KEY=your_site_key_here
TURNSTILE_SECRET_KEY=your_secret_key_here
```

---

## Security Headers (Transform Rules)

Add these response headers via Transform Rules in Cloudflare Dashboard:

**Rules > Transform Rules > Modify Response Headers**

### Rule 1: Global Security Headers

**When:** All traffic (or specific paths)

**Then set headers:**
```
X-Content-Type-Options: nosniff
X-Frame-Options: DENY
Referrer-Policy: strict-origin-when-cross-origin
Permissions-Policy: geolocation=(), microphone=(), camera=(), payment=(), usb=()
Cross-Origin-Opener-Policy: same-origin
```

### Rule 2: CSP for Public Pages

**When:** `http.request.uri.path matches "^/(shorten|report|about)"` OR static pages

**Then set headers:**
```
Content-Security-Policy: default-src 'self'; script-src 'self' https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; form-action 'self'; base-uri 'self'
```

### Rule 3: Strict CSP for Warning Pages

**When:** Response from warning/block endpoints (set by app)

**Note:** Warning pages set their own CSP headers in Go code. This is a backup.

### Deprecated Headers (DO NOT USE)

The following headers are deprecated and should NOT be set:
- `X-XSS-Protection` - Deprecated, can cause security issues in modern browsers
- `Public-Key-Pins` - Deprecated, can cause lockout issues

---

## Firewall Events Monitoring

Set up notifications for:
- High volume of blocked requests (>1000/hour)
- Rate limit triggers (>100/hour)
- Challenge failures (>50/hour)

---

## Recommended Additional Settings

### Bot Fight Mode
Enable in Security > Bots > Bot Fight Mode

### Under Attack Mode
Keep disabled but ready to enable during attacks

### Security Level
Set to "Medium" for general traffic

### Challenge Passage
Set to 30 minutes (default)
