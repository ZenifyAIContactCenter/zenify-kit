#!/usr/bin/env bash
# One-time setup so *.test names resolve locally and Caddy's local HTTPS is trusted.
#
#   sudo bash localenv/scripts/setup-test-domains.sh          # install
#   sudo bash localenv/scripts/setup-test-domains.sh --undo   # remove
#
# Needs the `dns` and `caddy` services of localenv running first
# (docker compose up -d dns caddy) — the Caddy root CA is created on first start.
#
# What it does:
#   1. systemd-resolved drop-in: route ONLY the "test" domain to 127.0.0.2 (CoreDNS
#      container). Every other lookup is untouched.
#   2. Trust Caddy's local root CA: system store (curl, Node with --use-openssl-ca,
#      Java via update-ca-certificates hooks) + the user's NSS dbs (Chrome, Firefox).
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
USER_HOME="$(getent passwd "$USER_NAME" | cut -d: -f6)"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LOCALENV="$(dirname "$SCRIPT_DIR")"
CA_SRC="$LOCALENV/data/caddy/caddy/pki/authorities/local/root.crt"
DROPIN=/etc/systemd/resolved.conf.d/zenify-test.conf
CA_DST=/usr/local/share/ca-certificates/zenify-local-caddy.crt
NSS_NICK="Zenify local (Caddy)"

nss_dbs() {
  # Chrome/Chromium (Linux) + every Firefox profile, deb or snap install.
  local d
  [[ -f "$USER_HOME/.pki/nssdb/cert9.db" ]] && echo "$USER_HOME/.pki/nssdb"
  for d in "$USER_HOME"/.mozilla/firefox/*/ "$USER_HOME"/snap/firefox/common/.mozilla/firefox/*/; do
    [[ -f "$d/cert9.db" ]] && echo "${d%/}"
  done
  return 0
}

if [[ "${1:-}" == "--undo" ]]; then
  rm -f "$DROPIN" && systemctl restart systemd-resolved
  rm -f "$CA_DST" && update-ca-certificates --fresh >/dev/null
  if command -v certutil >/dev/null; then
    while read -r db; do
      sudo -u "$USER_NAME" certutil -d "sql:$db" -D -n "$NSS_NICK" 2>/dev/null || true
    done < <(nss_dbs)
  fi
  echo "Removed: resolved drop-in, system CA, browser NSS entries."
  exit 0
fi

# 1. DNS: *.test -> CoreDNS on 127.0.0.2
mkdir -p /etc/systemd/resolved.conf.d
cat > "$DROPIN" <<'EOF'
# Added by zenify localenv/scripts/setup-test-domains.sh — route *.test to the
# local CoreDNS container (localenv service `dns`, 127.0.0.2:53). Remove: --undo
[Resolve]
DNS=127.0.0.2
Domains=~test
EOF
systemctl restart systemd-resolved
echo "[1/2] DNS drop-in written: $DROPIN"

# 2. Trust Caddy's local CA
if [[ ! -f "$CA_SRC" ]]; then
  echo "Caddy root CA not found at $CA_SRC — start it first: (cd $LOCALENV && docker compose up -d caddy)" >&2
  exit 1
fi
install -m 0644 "$CA_SRC" "$CA_DST"
update-ca-certificates >/dev/null
echo "[2/2] System CA installed: $CA_DST"

if ! command -v certutil >/dev/null; then
  apt-get install -y libnss3-tools >/dev/null
fi
while read -r db; do
  sudo -u "$USER_NAME" certutil -d "sql:$db" -D -n "$NSS_NICK" 2>/dev/null || true
  sudo -u "$USER_NAME" certutil -d "sql:$db" -A -t "C,," -n "$NSS_NICK" -i "$CA_DST"
  echo "      browser trust store updated: $db"
done < <(nss_dbs)

echo
echo "Check:  resolvectl query api.zenify.test   ->  127.0.0.1"
echo "        curl https://kafka-ui.zenify.test   ->  no certificate error"
echo "Restart Chrome/Firefox so they pick up the new CA."
echo "Firefox with DNS-over-HTTPS on: about:config -> network.trr.excluded-domains -> add 'test'."
