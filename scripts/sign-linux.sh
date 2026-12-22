#!/usr/bin/env bash
set -euo pipefail

if [ -z "${LINUX_GPG_PRIVATE_KEY_BASE64:-}" ]; then
  echo "LINUX_GPG_PRIVATE_KEY_BASE64 is not configured; skipping Linux artifact signing."
  exit 0
fi

export GNUPGHOME="$(mktemp -d "${RUNNER_TEMP:-/tmp}/openrmm-gnupg.XXXXXX")"
chmod 700 "$GNUPGHOME"
cleanup() {
  rm -rf "$GNUPGHOME"
}
trap cleanup EXIT

printf '%s' "$LINUX_GPG_PRIVATE_KEY_BASE64" | base64 -d > "$GNUPGHOME/signing.key"
gpg --batch --import "$GNUPGHOME/signing.key" >/dev/null 2>&1
rm -f "$GNUPGHOME/signing.key"

key_args=()
if [ -n "${LINUX_GPG_KEY_ID:-}" ]; then
  key_args+=(--local-user "$LINUX_GPG_KEY_ID")
fi
sign_args=(--batch --yes --armor --detach-sign)
if [ -n "${LINUX_GPG_PASSPHRASE:-}" ]; then
  sign_args+=(--pinentry-mode loopback --passphrase "$LINUX_GPG_PASSPHRASE")
fi

signed=0
for artifact in "$@"; do
  [ -f "$artifact" ] || continue
  case "$artifact" in
    *.asc|*.sig) continue ;;
  esac
  rm -f "${artifact}.asc"
  gpg "${sign_args[@]}" "${key_args[@]}" --output "${artifact}.asc" "$artifact"
  gpg --batch --verify "${artifact}.asc" "$artifact" >/dev/null 2>&1
  echo "Signed and verified $artifact"
  signed=$((signed + 1))
done

if [ "$signed" -eq 0 ]; then
  echo "No Linux artifacts were signed." >&2
  exit 1
fi
