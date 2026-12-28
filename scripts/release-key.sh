#!/usr/bin/env bash
# Writes the signing key from the secrets to KEYSTORE_FILE and checks that all four fit together.
set -euo pipefail

error() { echo "::error::$1 docs/RELEASING.md explains the signing secrets." >&2; exit 1; }

missing=()
for name in KEYSTORE_BASE64 KEYSTORE_PASSWORD KEY_ALIAS KEY_PASSWORD; do
  [[ -n ${!name:-} ]] || missing+=("$name")
done
((${#missing[@]} == 0)) || error "These repository secrets are not set: ${missing[*]}."

umask 077
base64 -d <<<"$KEYSTORE_BASE64" >"$KEYSTORE_FILE" 2>/dev/null || error "KEYSTORE_BASE64 is not valid base64."
keytool -list -keystore "$KEYSTORE_FILE" -storepass:env KEYSTORE_PASSWORD >/dev/null 2>&1 ||
  error "KEYSTORE_BASE64 is not a keystore, or KEYSTORE_PASSWORD is not its password."
keytool -list -keystore "$KEYSTORE_FILE" -storepass:env KEYSTORE_PASSWORD -alias "$KEY_ALIAS" >/dev/null 2>&1 ||
  error "The keystore has no key with the name in KEY_ALIAS."
# Only signing something shows that the password of the key is right.
probe=$(mktemp -d)
trap 'rm -rf "$probe"' EXIT
echo probe >"$probe/file"
jar -cf "$probe/probe.jar" -C "$probe" file
jarsigner -keystore "$KEYSTORE_FILE" -storepass:env KEYSTORE_PASSWORD -keypass:env KEY_PASSWORD \
  "$probe/probe.jar" "$KEY_ALIAS" >/dev/null 2>&1 || error "KEY_PASSWORD is not the password of the key."
echo "The signing key works."
