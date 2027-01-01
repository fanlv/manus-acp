#!/bin/sh
# Exercise the release installer against local assets using a disposable HOME.
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
export HOME="$work/test user" ASSETS="$PWD/dist"
export PATH="$work:$PATH"
mkdir -p "$HOME/.manus-acp/sessions"
touch "$HOME/.manus-acp/sessions/keep"
cat > "$work/curl" <<'CURL'
#!/bin/sh
set -eu
out=
head= redirect=
while [ "$#" -gt 0 ]; do
    case "$1" in
        -I) head=1 ;;
        -w) shift; redirect=$1 ;;
        -o) shift; out=$1 ;;
        https://*) url=$1 ;;
    esac
    shift
done
base=https://github.com/fanlv/manus-acp/releases
case "$url" in
    "$base/latest")
        [ "$head" = 1 ] && [ "$redirect" = '%{redirect_url}' ] || exit 2
        printf '%s/tag/v%s' "$base" "$(cat "$ASSETS/VERSION")" ;;
    "$base/download/v$(cat "$ASSETS/VERSION")/"*)
        cp "$ASSETS/${url##*/}" "$out"
        if [ "${CORRUPT:-}" = 1 ]; then printf '\nbroken\n' >> "$out"; fi ;;
    *) exit 2 ;;
esac
CURL
chmod +x "$work/curl"
version=$(cat dist/VERSION)
bin="$HOME/.local/bin/manus-acp"
sh dist/install.sh
[ "$("$bin" --version)" = "manus-acp $version" ]
sh dist/install.sh --version "v$version"
if CORRUPT=1 sh dist/install.sh; then
    echo 'Accepted a corrupted binary' >&2
    exit 1
fi
[ "$("$bin" --version)" = "manus-acp $version" ]
sh dist/install.sh --uninstall
sh dist/install.sh --uninstall
[ ! -e "$bin" ]
[ -f "$HOME/.manus-acp/sessions/keep" ]
ln -s "$HOME/.manus-acp/sessions/keep" "$bin"
if sh dist/install.sh --uninstall; then
    echo 'Removed a foreign symlink' >&2
    exit 1
fi
[ -L "$bin" ]
[ -f "$HOME/.manus-acp/sessions/keep" ]
echo 'Release installer checks passed'
