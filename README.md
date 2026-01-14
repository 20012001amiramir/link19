<div align="center">
  <h1>Link19</h1>
  <p><strong>Telegram-first URL Shortener with Analytics & Security</strong></p>

  <p>
    <a href="https://link19.ru">Demo</a> |
    <a href="https://t.me/link19_bot">Telegram Bot</a> |
    <a href="#features">Features</a> |
    <a href="#quick-start">Quick Start</a>
  </p>

  <p>
    <img src="https://img.shields.io/badge/Go-1.21+-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go">
    <img src="https://img.shields.io/badge/License-MIT-green?style=for-the-badge" alt="License">
    <img src="https://img.shields.io/badge/Docker-Ready-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker">
    <img src="https://img.shields.io/badge/Telegram-Bot-26A5E4?style=for-the-badge&logo=telegram&logoColor=white" alt="Telegram">
  </p>
</div>

---

## Features

| Feature | Description |
|---------|-------------|
| **Telegram Bot** | Create & manage short links directly in Telegram |
| **Analytics** | Track clicks, geography, devices, referrers, UTM parameters |
| **Security** | PhishTank, URLhaus, Google Safe Browsing integration |
| **Smart Links** | A/B testing, geo-routing, device targeting |
| **Interstitial** | Customizable warning pages before redirect |
| **Admin Panel** | Full management with RBAC & 2FA |
| **Self-hosted** | Easy Docker deployment |

## Quick Start

### Docker (Recommended)

```bash
git clone https://github.com/20012001amiramir/link19.git
cd link19

# Configure
cp .env.example .env
nano .env  # Edit with your settings

# Start
docker compose up -d
```

Your Link19 instance will be available at `https://yourdomain.com`

### Manual Build

```bash
# Build
go build -o bin/api cmd/api/main.go
go build -o bin/bot cmd/bot/main.go

# Run (requires PostgreSQL and Redis)
./bin/api
./bin/bot
```

## Configuration

| Variable | Description | Required |
|----------|-------------|----------|
| `TELEGRAM_BOT_TOKEN` | Bot token from @BotFather | Yes |
| `POSTGRES_PASSWORD` | PostgreSQL password | Yes |
| `DOMAIN` | Your domain name | Yes |
| `ADMIN_PASSWORD` | Admin panel password | Yes |
| `GOOGLE_SAFE_BROWSING_API_KEY` | URL safety check | No |
| `TURNSTILE_SITE_KEY` | Cloudflare Turnstile (anti-bot) | No |

See [.env.example](.env.example) for all configuration options.

## Architecture

```
                                   +------------------+
                                   |    Telegram      |
                                   |      Bot         |
                                   +--------+---------+
                                            |
+------------------+               +--------v---------+               +------------------+
|                  |               |                  |               |                  |
|      Caddy       +-------------->+    Link19 API    +-------------->+   PostgreSQL     |
|   (SSL/HTTPS)    |               |                  |               |                  |
|                  |               +--------+---------+               +------------------+
+------------------+                        |
                                            |
                                   +--------v---------+
                                   |                  |
                                   |      Redis       |
                                   |     (Cache)      |
                                   |                  |
                                   +------------------+
```

## API Endpoints

### Public

| Method | Endpoint | Description |
|--------|----------|-------------|
| `POST` | `/shorten` | Create short link (rate limited) |
| `GET` | `/{code}` | Redirect to original URL |

### Authenticated (requires `X-API-Key` header)

| Method | Endpoint | Description |
|--------|----------|-------------|
| `POST` | `/api/shorten` | Create short link |
| `GET` | `/api/stats/{code}` | Get link statistics |

### Admin Panel

Available at `/admin` with login/password authentication and optional 2FA.

## Telegram Bot Commands

| Command | Description |
|---------|-------------|
| `/start` | Start the bot |
| `/new` | Create new short link |
| `/my` | View your links |
| `/stats` | View statistics |
| `/settings` | Configure notifications |
| `/premium` | Subscription info |

## Security Features

- **Rate Limiting**: Protects against brute force
- **URL Safety**: Checks against malware/phishing databases
- **CSRF Protection**: Nonce-based form protection
- **Admin 2FA**: TOTP-based authentication
- **Audit Logs**: All admin actions logged
- **Human Challenge**: Optional Cloudflare Turnstile

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) first.

```bash
# Fork and clone
git clone https://github.com/YOUR_USERNAME/link19.git

# Install dependencies
go mod download

# Run tests
go test ./...
```

## License

MIT License - see [LICENSE](LICENSE)

## Links

- **Website**: [link19.ru](https://link19.ru)
- **Telegram Bot**: [@link19_bot](https://t.me/link19_bot)
- **Issues**: [GitHub Issues](https://github.com/20012001amiramir/link19/issues)

---

<div align="center">
  <sub>Made with Go by <a href="https://github.com/20012001amiramir">@20012001amiramir</a></sub>
</div>
