#!/bin/sh
set -eu

PORT="${PORT:-3001}"
PUBLIC_API_URL="${ZAKURA_PUBLIC_API_URL:-${VITE_API_BASE_URL:-${NEXT_PUBLIC_API_BASE_URL:-}}}"
PUBLIC_API_URL="$(printf '%s' "$PUBLIC_API_URL" | sed 's:/*$::')"
INTERNAL_API_URL="${ZAKURA_API_URL:-}"
INTERNAL_API_URL="$(printf '%s' "$INTERNAL_API_URL" | sed 's:/*$::')"

# Escape backslashes and double quotes for safe JS string literal
ESCAPED_PUBLIC_API="$(printf '%s' "$PUBLIC_API_URL" | sed 's/\\/\\\\/g; s/"/\\"/g')"

if [ -n "$ESCAPED_PUBLIC_API" ]; then
  printf 'window.__ZAKURA_CONFIG__ = { apiBaseUrl: "%s" };\n' "$ESCAPED_PUBLIC_API" > /usr/share/nginx/html/config.js
else
  printf 'window.__ZAKURA_CONFIG__ = window.__ZAKURA_CONFIG__ || {};\n' > /usr/share/nginx/html/config.js
fi

API_PROXY_BLOCK=""
if [ -z "$PUBLIC_API_URL" ] && [ -n "$INTERNAL_API_URL" ]; then
  API_PROXY_BLOCK="
    resolver 127.0.0.11 ipv6=off valid=30s;
    location /api/ {
        set \$zakura_upstream ${INTERNAL_API_URL};
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection \$connection_upgrade;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
        proxy_pass \$zakura_upstream;
    }
"
fi

cat > /etc/nginx/conf.d/default.conf <<EOF
map \$http_upgrade \$connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen ${PORT};
    server_name _;

    root /usr/share/nginx/html;
    index index.html;

    gzip on;
    gzip_types text/plain text/css application/json application/javascript text/xml application/xml image/svg+xml application/wasm application/manifest+json;
    gzip_min_length 1024;

    add_header X-Content-Type-Options "nosniff" always;
    add_header Referrer-Policy "strict-origin-when-cross-origin" always;
    add_header X-Frame-Options "DENY" always;

    client_max_body_size 100m;

    location = /config.js {
        add_header Cache-Control "no-store" always;
        add_header X-Content-Type-Options "nosniff" always;
        try_files \$uri =404;
    }

    location /assets/ {
        add_header Cache-Control "public, max-age=31536000, immutable" always;
        add_header X-Content-Type-Options "nosniff" always;
        try_files \$uri =404;
    }
${API_PROXY_BLOCK}
    location / {
        try_files \$uri \$uri/ /index.html;
    }
}
EOF

exec nginx -g 'daemon off;'
