#!/bin/sh
# Install or upgrade a GitHub Release for the current user.
set -eu

releases=https://github.com/fanlv/manus-acp/releases

fail() {
    printf 'manus-acp: %s\n' "$*" >&2
    exit 1
}

fetch() {
    curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --connect-timeout 15 "$@"
}

main() {
    case ${HOME:-} in
        /*) ;;
        *) fail 'HOME must be an absolute path' ;;
    esac
    bindir="$HOME/.local/bin"
    target="$bindir/manus-acp"
    if [ -L "$target" ] || { [ -e "$target" ] && [ ! -f "$target" ]; }; then
        fail "refusing to modify a link or non-regular file at $target"
    fi

    if [ "$#" -eq 0 ]; then
        location=$(fetch --no-location -I -o /dev/null -w '%{redirect_url}' "$releases/latest")
        case "$location" in
            "$releases/tag/v"*) version=${location#"$releases/tag/v"} ;;
            *) fail 'invalid latest release redirect' ;;
        esac
    elif [ "$#" -eq 1 ] && [ "$1" = --uninstall ]; then
        rm -f "$target"
        printf 'Removed %s. Session data and credentials were kept.\n' "$target"
        return
    elif [ "$#" -eq 2 ] && [ "$1" = --version ]; then
        version=${2#v}
    else
        fail 'usage: sh install.sh [--version X.Y.Z | --uninstall]'
    fi
    case "$version" in
        ''|*[!0-9.]*) fail 'invalid release version' ;;
    esac
    printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || fail 'invalid release version'
    case "$(uname -s)" in
        Darwin) os=darwin ;;
        Linux) os=linux ;;
        *) fail 'supported operating systems are macOS and Linux' ;;
    esac
    case "$(uname -m)" in
        arm64|aarch64) arch=arm64 ;;
        x86_64|amd64) arch=amd64 ;;
        *) fail 'supported architectures are arm64 and amd64' ;;
    esac

    asset="manus-acp-$os-$arch"
    base="$releases/download/v$version"
    mkdir -p "$bindir"
    tmp=$(mktemp -d "$bindir/.manus-acp.XXXXXXXX")
    trap 'rm -rf "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM
    fetch -o "$tmp/checksums" "$base/sha256sums.txt"
    fetch -o "$tmp/$asset" "$base/$asset"
    expected=$(awk -v name="$asset" '$2 == name {print $1}' "$tmp/checksums")
    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum < "$tmp/$asset")
    elif command -v shasum >/dev/null 2>&1; then
        actual=$(shasum -a 256 < "$tmp/$asset")
    else
        fail 'install shasum or sha256sum to verify this release'
    fi
    [ "$expected" = "${actual%% *}" ] || fail "SHA-256 mismatch for $asset"
    chmod 755 "$tmp/$asset"
    [ "$("$tmp/$asset" --version)" = "manus-acp $version" ] || fail 'binary version mismatch'
    mv -f "$tmp/$asset" "$target"
    printf 'Installed manus-acp %s at %s\n' "$version" "$target"
    case ":${PATH:-}:" in
        *":$bindir:"*) ;;
        *) printf '%s\n' 'For terminal use, add this to your shell profile: export PATH="$HOME/.local/bin:$PATH"' ;;
    esac
}

main "$@"
