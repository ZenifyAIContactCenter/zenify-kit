#!/usr/bin/env bash
# One-time setup so *.test names resolve locally and Caddy's local HTTPS is trusted (macOS).
#
#   sudo bash localenv/scripts/setup-test-domains.sh          # install
#   sudo bash localenv/scripts/setup-test-domains.sh --undo   # remove
#
# Needs the `dns` and `caddy` services of localenv running first
# (docker compose up -d dns caddy) — the Caddy root CA is created on first start.
#
# What it does (idempotent; --undo reverses it):
#   1. /etc/resolver/test: send ONLY the "test" domain to CoreDNS (127.0.0.1:53,
#      published by the `dns` container). Every other lookup is untouched.
#   2. Trust Caddy's local root CA in the System keychain, and in the user's
#      Firefox profiles when certutil is installed.
set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo "Run with sudo: sudo bash $0 ${1:-}" >&2
  exit 1
fi

USER_NAME="${SUDO_USER:-}"
if [[ -z "$USER_NAME" || "$USER_NAME" == root ]]; then
  echo "Run through sudo from your normal user (SUDO_USER is empty)." >&2
  exit 1
fi
USER_HOME="$(dscl . -read "/Users/$USER_NAME" NFSHomeDirectory | awk '{print $2}')"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LOCALENV="$(dirname "$SCRIPT_DIR")"
CA_SRC="$LOCALENV/data/caddy/caddy/pki/authorities/local/root.crt"
RESOLVER=/etc/resolver/test
KEYCHAIN=/Library/Keychains/System.keychain
CA_CN="Caddy Local Authority"
NSS_NICK="Zenify local (Caddy)"

firefox_dbs() {
  local d
  for d in "$USER_HOME"/Library/Application\ Support/Firefox/Profiles/*/; do
    [[ -f "$d/cert9.db" ]] && echo "${d%/}"
  done
  return 0
}

remove_keychain_ca() {
  # Remove every System keychain cert carrying the Caddy local CA name (idempotent).
  while security find-certificate -c "$CA_CN" "$KEYCHAIN" >/dev/null 2>&1; do
    security delete-certificate -c "$CA_CN" "$KEYCHAIN" >/dev/null || break
  done
}

if [[ "${1:-}" == "--undo" ]]; then
  rm -f "$RESOLVER"
  remove_keychain_ca
  if command -v certutil >/dev/null; then
    while read -r db; do
      sudo -u "$USER_NAME" certutil -d "sql:$db" -D -n "$NSS_NICK" 2>/dev/null || true
    done < <(firefox_dbs)
  fi
  echo "Removed: resolver file, System keychain CA, Firefox entries."
  exit 0
fi

# 1. DNS: *.test -> CoreDNS published on 127.0.0.1:53
mkdir -p /etc/resolver
printf '%s\n' \
  '# Added by zenify localenv/scripts/setup-test-domains.sh — route *.test to the' \
  '# local CoreDNS container (localenv service `dns`). Remove: --undo' \
  'nameserver 127.0.0.1' \
  'port 53' > "$RESOLVER"
echo "[1/2] Resolver written: $RESOLVER"

# 2. Trust Caddy's local CA
if [[ ! -f "$CA_SRC" ]]; then
  echo "Caddy root CA not found at $CA_SRC — start it first: (cd $LOCALENV && docker compose up -d caddy)" >&2
  exit 1
fi
remove_keychain_ca
security add-trusted-cert -d -r trustRoot -k "$KEYCHAIN" "$CA_SRC"
echo "[2/2] System keychain CA installed"

if command -v certutil >/dev/null; then
  while read -r db; do
    sudo -u "$USER_NAME" certutil -d "sql:$db" -D -n "$NSS_NICK" 2>/dev/null || true
    sudo -u "$USER_NAME" certutil -d "sql:$db" -A -t "C,," -n "$NSS_NICK" -i "$CA_SRC"
    echo "      Firefox trust store updated: $db"
  done < <(firefox_dbs)
fi

echo
echo "Check:  scutil --dns | grep -A3 'domain   : test'"
echo "        curl https://kafka-ui.zenify.test   ->  no certificate error"
echo "Restart your browsers so they pick up the new CA."
echo "Firefox with DNS-over-HTTPS on: about:config -> network.trr.excluded-domains -> add 'test'."
