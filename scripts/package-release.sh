#!/bin/sh
set -eu
export LC_ALL=C

if [ "$#" -ne 3 ]; then
    printf '%s\n' 'Usage: sh scripts/package-release.sh VERSION HTTPS_RELEASE_ASSET_BASE OUTPUT_DIRECTORY' >&2
    exit 2
fi

version=$1
base_url=${2%/}
# Keep release metadata literal in sed replacements and generated shell strings.
case "$version" in
    ''|*[!A-Za-z0-9._+-]*)
        printf '%s\n' 'Use a release version containing only letters, digits, dots, underscores, pluses or hyphens.' >&2
        exit 2
        ;;
esac
case "$base_url" in
    *[!A-Za-z0-9._~:/%+-]*) base_url= ;;
esac
case "$base_url" in
    https://[A-Za-z0-9]*) ;;
    *)
        printf '%s\n' 'Use a public HTTPS release asset directory URL without credentials or a query.' >&2
        exit 2
        ;;
esac
if [ "$(uname -s)/$(uname -m)" != Linux/x86_64 ]; then
    printf '%s\n' 'Package this release on Linux amd64 to run its bundled policy validator.' >&2
    exit 1
fi

source_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
mkdir -p -- "$3"
output_dir=$(CDPATH= cd -- "$3" && pwd -P)
stage=$(mktemp -d "$output_dir/.thinkgear-release.XXXXXXXX")
trap 'rm -rf -- "$stage"' 0
trap 'exit 1' HUP INT TERM

asset=thinkgear-linux-amd64
(
    cd "$source_dir"
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 go build -trimpath -o "$stage/$asset" ./cmd/thinkgear
)
"$stage/$asset" --config "$stage/thinkgear.toml" config init > /dev/null
checksum=$(sha256sum < "$stage/$asset")
digest=${checksum%% *}
sed -e "s|@VERSION@|$version|g" \
    -e "s|@URL@|$base_url/$asset|g" \
    -e "s|@SHA256@|$digest|g" "$source_dir/scripts/install.sh.in" > "$stage/install.sh"
sh -n "$stage/install.sh"

mv -fT -- "$stage/$asset" "$output_dir/$asset"
mv -fT -- "$stage/install.sh" "$output_dir/install.sh"
printf 'Staged ThinkPixelGear %s in %s\nSHA-256 %s  %s\n' "$version" "$output_dir" "$digest" "$asset"
