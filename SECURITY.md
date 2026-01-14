# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in Link19, please **DO NOT** open a public issue.

Instead, please report it responsibly:

1. **Email**: Send details to the repository owner
2. **Telegram**: Contact via [@link19_bot](https://t.me/link19_bot) with "SECURITY" in the message

Please include:
- Description of the vulnerability
- Steps to reproduce
- Potential impact
- Any suggested fixes

We will respond within 48 hours and work with you to address the issue.

## Security Best Practices

When deploying Link19, follow these guidelines:

### 1. Secrets Management

```bash
# Generate strong secrets
openssl rand -hex 32

# Never commit .env files
# Use environment variables in production
```

### 2. Environment Configuration

- Keep `.env` file secure and never commit it
- Use strong, unique passwords for:
  - `POSTGRES_PASSWORD`
  - `ADMIN_PASSWORD`
  - `INTERNAL_API_KEY`
- Generate random secrets for:
  - `NONCE_SECRET_KEY`
  - `WARNING_SECRET_KEY`
  - `CHALLENGE_SECRET_KEY`

### 3. Network Security

- Always use HTTPS in production (Caddy handles this automatically)
- Keep ports 5432 (PostgreSQL) and 6379 (Redis) internal only
- Use firewall rules to restrict access

### 4. Updates

- Regularly update dependencies (`go get -u ./...`)
- Keep Docker images updated
- Monitor security advisories for used packages

### 5. Monitoring

- Enable Telegram alerts for suspicious activity
- Review admin panel audit logs regularly
- Monitor rate limit violations

## Supported Versions

| Version | Supported          |
| ------- | ------------------ |
| 1.x.x   | :white_check_mark: |

## Security Features

Link19 includes several security features:

- **Rate Limiting**: Prevents brute force attacks
- **CSRF Protection**: Nonce-based protection for forms
- **URL Safety Checks**: Google Safe Browsing, PhishTank, URLhaus integration
- **Admin 2FA**: TOTP-based two-factor authentication
- **Audit Logging**: All admin actions are logged
- **Human Challenge**: Cloudflare Turnstile for bot protection
