#!/bin/sh
# Coolify: run the OpenBao server and keep it unsealed. File storage comes back
# sealed after every restart (host reboot, Docker restart, OOM), and openbao-init
# only runs on a deploy, so this watches the seal and unseals with the key that
# openbao-init saved in /state. Before the first deploy there is no key yet:
# openbao-init initialises and unseals, and this loop takes over afterwards.
set -eu
export BAO_ADDR=${BAO_ADDR:-http://127.0.0.1:8200}

unseal_key() {
  [ -s /state/init.json ] || return 0
  tr -d '\n ' < /state/init.json | sed -n 's/.*"unseal_keys_b64":\["\([^"]*\)".*/\1/p'
}

(
  while :; do
    sleep 5
    if wget -q -O - "$BAO_ADDR/v1/sys/seal-status" 2>/dev/null | tr -d ' ' | grep -q '"sealed":true'; then
      KEY=$(unseal_key)
      if [ -n "$KEY" ] && bao operator unseal "$KEY" >/dev/null 2>&1; then
        echo "serve.sh: OpenBao was sealed; unsealed it"
      fi
    fi
  done
) &

exec docker-entrypoint.sh "$@"
