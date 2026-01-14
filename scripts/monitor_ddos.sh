#!/bin/bash
# DDoS Monitoring Script for Link19

echo "=== Link19 DDoS Monitor ==="
echo "Date: $(date)"
echo ""

# 1. Current HTTP connections
echo "=== Current HTTP Connections ==="
netstat -an | grep :80 | wc -l
echo ""

# 2. Top 10 IPs accessing the server (last hour)
echo "=== Top 10 IPs (last hour) ==="
if [ -f /var/log/nginx/link19.ru.access.log ]; then
    tail -n 10000 /var/log/nginx/link19.ru.access.log | awk '{print $1}' | sort | uniq -c | sort -rn | head -10
else
    echo "Log file not found"
fi
echo ""

# 3. Rate limit hits in Nginx
echo "=== Rate Limit Hits (last 100 lines) ==="
if [ -f /var/log/nginx/link19.ru.error.log ]; then
    tail -n 100 /var/log/nginx/link19.ru.error.log | grep "limiting requests" | wc -l
else
    echo "Error log not found"
fi
echo ""

# 4. 429 Responses (Too Many Requests)
echo "=== 429 Responses (last hour) ==="
if [ -f /var/log/nginx/link19.ru.access.log ]; then
    tail -n 10000 /var/log/nginx/link19.ru.access.log | grep " 429 " | wc -l
else
    echo "Log file not found"
fi
echo ""

# 5. Fail2Ban banned IPs
echo "=== Fail2Ban Banned IPs ==="
fail2ban-client status nginx-ratelimit 2>/dev/null | grep "Banned IP" || echo "None"
fail2ban-client status nginx-api-abuse 2>/dev/null | grep "Banned IP" || echo "None"
echo ""

# 6. Redis memory usage
echo "=== Redis Memory Usage ==="
if command -v docker &> /dev/null; then
    docker exec redirectpro-redis redis-cli INFO memory 2>/dev/null | grep "used_memory_human" || echo "Redis container not running"
else
    echo "Docker not available"
fi
echo ""

# 7. Docker container stats
echo "=== Docker Container Stats ==="
if command -v docker &> /dev/null; then
    docker stats --no-stream --format "table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}" 2>/dev/null || echo "No containers running"
else
    echo "Docker not available"
fi
echo ""

# 8. System load
echo "=== System Load ==="
uptime
echo ""

# 9. Disk usage
echo "=== Disk Usage ==="
df -h / | tail -1
echo ""

# Alert if connections exceed threshold
CONNECTIONS=$(netstat -an | grep :80 | wc -l 2>/dev/null || echo "0")
if [ "$CONNECTIONS" -gt 1000 ]; then
    echo "🚨 WARNING: High connection count ($CONNECTIONS > 1000)"
    echo "Consider enabling Cloudflare 'Under Attack Mode'"
    echo ""
fi

# Alert if too many 429 responses
RATE_LIMITS=$(tail -n 10000 /var/log/nginx/link19.ru.access.log 2>/dev/null | grep " 429 " | wc -l || echo "0")
if [ "$RATE_LIMITS" -gt 100 ]; then
    echo "⚠️  NOTICE: High rate limit hits ($RATE_LIMITS in last hour)"
    echo "This is normal under attack - rate limiting is working"
    echo ""
fi

echo "=== Monitor Complete ==="
