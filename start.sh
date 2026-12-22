#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/frigate"

if [ ! -f config/config.yml ]; then
  echo "Не найден frigate/config/config.yml. Сначала запустите: python3 install.py" >&2
  exit 1
fi

export FRIGATE_IMAGE="${FRIGATE_IMAGE:-ghcr.io/blakeblackshear/frigate:stable}"
export FRIGATE_HTTP_PORT="${FRIGATE_HTTP_PORT:-80}"

if docker info >/dev/null 2>&1; then
  docker compose up -d
else
  sudo env FRIGATE_IMAGE="$FRIGATE_IMAGE" FRIGATE_HTTP_PORT="$FRIGATE_HTTP_PORT" docker compose up -d
fi

ips="$(hostname -I 2>/dev/null | tr ' ' '\n' | grep -E '^([0-9]{1,3}\.){3}[0-9]{1,3}$' | grep -v '^127\.' | sort -u || true)"

echo
echo "Frigate запущен. Панель:"
if [ -n "$ips" ]; then
  while IFS= read -r ip; do
    if [ "$FRIGATE_HTTP_PORT" = "80" ]; then
      echo "  http://$ip/"
    else
      echo "  http://$ip:$FRIGATE_HTTP_PORT/"
    fi
  done <<< "$ips"
else
  echo "  http://localhost/"
fi
