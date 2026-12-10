#!/bin/sh
# skillbook: download the one binary for this machine and let it install the skills.
#
#   curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | sh -s -- gitcommit --all
#
# Whatever follows `--` goes to `skillbook install`: skill names, and --claude --codex --agy
# --kiro or --all. With nothing named, every skill is installed for the agents this machine has.
#
#   SKILLBOOK_VERSION=v1.2.3   install this release instead of the latest
#   SKILLBOOK_HOME=/some/dir   keep the binary there instead of ~/.skillbook
#
# Linux and macOS, x86-64 and arm64; also Git Bash on Windows (PowerShell: install.ps1).
# Needs curl or wget, nothing else. Plain POSIX sh: no bash, no Python.
set -eu

REPO="osrbck/skillbook"

fail() {
  echo "skillbook: $*" >&2
  exit 1
}

fetch() { # <url> <file>
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 2 -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    fail "curl or wget is needed to download the binary"
  fi
}

sha256() { # <file>, prints the hash or nothing when this machine has no tool for it
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

# The whole script is one function that is called on the last line, so a download that was cut
# short runs nothing at all.
main() {
  ext=""
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    MINGW* | MSYS* | CYGWIN*) os=windows ext=".exe" ;;
    *) fail "no build for $(uname -s). See https://github.com/$REPO/releases" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) fail "no build for $(uname -m). With Go installed: go install github.com/$REPO/cmd/skillbook@latest && skillbook install" ;;
  esac
  # a shell running under Rosetta reports x86_64 on an Apple silicon Mac
  if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n hw.optional.arm64 2>/dev/null || echo 0)" = 1 ]; then
    arch=arm64
  fi

  asset="skillbook-$os-$arch$ext"
  if [ -n "${SKILLBOOK_VERSION:-}" ]; then
    base="https://github.com/$REPO/releases/download/$SKILLBOOK_VERSION"
  else
    base="https://github.com/$REPO/releases/latest/download"
  fi

  tmp="$(mktemp -d 2>/dev/null || mktemp -d -t skillbook)"
  trap 'rm -rf "$tmp"' EXIT INT TERM
  echo "Downloading $asset ..."
  fetch "$base/$asset" "$tmp/skillbook$ext" || fail "could not download $base/$asset"

  if fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" 2>/dev/null; then
    want="$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$tmp/SHA256SUMS")"
    got="$(sha256 "$tmp/skillbook$ext")"
    if [ -z "$got" ]; then
      echo "  (no sha256sum or shasum on this machine: the download was not verified)"
    elif [ "$want" != "$got" ]; then
      fail "the download does not match its checksum; nothing was installed"
    fi
  else
    echo "  (this release has no checksum file: the download was not verified)"
  fi

  chmod +x "$tmp/skillbook$ext"
  # `install` copies the binary to its own folder first, so this temporary one can go
  "$tmp/skillbook$ext" install "$@"
}

main "$@"
