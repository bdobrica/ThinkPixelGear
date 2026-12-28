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
host_platform="$(uname -s)/$(uname -m)"
case "$host_platform" in
    Linux/x86_64|Linux/amd64) host_asset=thinkgear-linux-amd64 ;;
    Linux/aarch64|Linux/arm64) host_asset=thinkgear-linux-arm64 ;;
    Darwin/x86_64|Darwin/amd64) host_asset=thinkgear-darwin-amd64 ;;
    Darwin/arm64|Darwin/aarch64) host_asset=thinkgear-darwin-arm64 ;;
    *)
        printf '%s\n' "Package this release on Linux or macOS (amd64 or arm64) to run its bundled policy validator (got $host_platform)." >&2
        exit 1
        ;;
esac

if command -v sha256sum > /dev/null 2>&1; then
    checksum() { sha256sum; }
elif command -v shasum > /dev/null 2>&1; then
    checksum() { shasum -a 256; }
else
    printf '%s\n' 'sha256sum or shasum is required.' >&2
    exit 1
fi

source_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
mkdir -p -- "$3"
output_dir=$(CDPATH= cd -- "$3" && pwd -P)
stage=$(mktemp -d "$output_dir/.thinkgear-release.XXXXXXXX")
trap 'rm -rf -- "$stage"' 0
trap 'exit 1' HUP INT TERM

build_target() {
    os=$1
    arch=$2
    asset="thinkgear-$os-$arch"
    (
        cd "$source_dir"
        if [ "$arch" = amd64 ]; then
            CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" GOAMD64=v1 go build -trimpath -o "$stage/$asset" ./cmd/thinkgear
        else
            CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -o "$stage/$asset" ./cmd/thinkgear
        fi
    )
}

digest_of() {
    sum=$(checksum < "$1")
    printf '%s\n' "${sum%% *}"
}

move_asset() {
    name=$1
    if [ -d "$output_dir/$name" ]; then
        printf 'Release output path %s is a directory.\n' "$output_dir/$name" >&2
        exit 1
    fi
    mv -f -- "$stage/$name" "$output_dir/$name"
}

build_target linux amd64
build_target linux arm64
build_target darwin amd64
build_target darwin arm64

"$stage/$host_asset" --config "$stage/thinkgear.toml" config init > /dev/null
"$stage/$host_asset" --config "$stage/thinkgear.toml" config validate > /dev/null

sha_linux_amd64=$(digest_of "$stage/thinkgear-linux-amd64")
sha_linux_arm64=$(digest_of "$stage/thinkgear-linux-arm64")
sha_darwin_amd64=$(digest_of "$stage/thinkgear-darwin-amd64")
sha_darwin_arm64=$(digest_of "$stage/thinkgear-darwin-arm64")

sed \
    -e "s|@VERSION@|$version|g" \
    -e "s|@URL_LINUX_AMD64@|$base_url/thinkgear-linux-amd64|g" \
    -e "s|@SHA256_LINUX_AMD64@|$sha_linux_amd64|g" \
    -e "s|@URL_LINUX_ARM64@|$base_url/thinkgear-linux-arm64|g" \
    -e "s|@SHA256_LINUX_ARM64@|$sha_linux_arm64|g" \
    -e "s|@URL_DARWIN_AMD64@|$base_url/thinkgear-darwin-amd64|g" \
    -e "s|@SHA256_DARWIN_AMD64@|$sha_darwin_amd64|g" \
    -e "s|@URL_DARWIN_ARM64@|$base_url/thinkgear-darwin-arm64|g" \
    -e "s|@SHA256_DARWIN_ARM64@|$sha_darwin_arm64|g" \
    "$source_dir/scripts/install.sh.in" > "$stage/install.sh"
sh -n "$stage/install.sh"
sha_install=$(digest_of "$stage/install.sh")

cat > "$stage/SHA256SUMS" <<EOF
$sha_install  install.sh
$sha_darwin_amd64  thinkgear-darwin-amd64
$sha_darwin_arm64  thinkgear-darwin-arm64
$sha_linux_amd64  thinkgear-linux-amd64
$sha_linux_arm64  thinkgear-linux-arm64
EOF

for name in \
    SHA256SUMS \
    install.sh \
    thinkgear-darwin-amd64 \
    thinkgear-darwin-arm64 \
    thinkgear-linux-amd64 \
    thinkgear-linux-arm64
do
    move_asset "$name"
done

printf 'Staged ThinkPixelGear %s in %s\n' "$version" "$output_dir"
cat "$output_dir/SHA256SUMS"
