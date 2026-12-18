#!/bin/sh
# BuildKit supplies TARGETARCH as "arm" for both arm/v6 and arm/v7. The
# variant is therefore part of the selection; falling back to amd64 would
# publish an executable that cannot run on 386/ARM images.
set -eu

TARGET_ARCH="${1:-}"
TARGET_VARIANT="${2:-}"
MTG_SUPPORTED="1"
case "${TARGET_ARCH}/${TARGET_VARIANT}" in
    386/*|i386/*)
        ARCH="32"
        XRAY_NAME="386"
        MTG_NAME="386"
        MTG_ARCH="386"
        MTG_SHA256="99c2f177730271b88d8f2404b2cf27d5ee997685f6d9118d4c8cac9c5aaedf50"
        ;;
    amd64/*|x86_64/*)
        ARCH="64"
        XRAY_NAME="amd64"
        MTG_NAME="amd64"
        MTG_ARCH="amd64"
        MTG_SHA256="7ef19d079d85f4e00d4f8334ec1f3f3c8718e3d0ed1f3109ea9a8673138a2102"
        ;;
    arm64/*|aarch64/*|arm64/v8)
        ARCH="arm64-v8a"
        XRAY_NAME="arm64"
        MTG_NAME="arm64"
        MTG_ARCH="arm64"
        MTG_SHA256="562a94dd4cafcb8f179b76cfeafb76da12747c8e230bc76235bf8746cc189644"
        ;;
    arm/v6|armv6/*|armv6)
        ARCH="arm32-v6"
        XRAY_NAME="arm32"
        MTG_NAME="arm"
        MTG_ARCH="armv6"
        MTG_SHA256="9b2061ba01661d60411798e0a63e6cbc9430c6c1398e1b20c01e4a66ca9a1d82"
        ;;
    arm/v5|armv5/*|armv5)
        ARCH="arm32-v5"
        XRAY_NAME="arm32"
        # mtg does not publish an ARMv5 artifact. Keep the image build
        # usable; MTProto is unavailable on this legacy target.
        MTG_SUPPORTED="0"
        ;;
    arm/v7|arm/*|arm|armv7/*|armv7|arm32/*|arm32)
        ARCH="arm32-v7a"
        XRAY_NAME="arm32"
        MTG_NAME="arm"
        MTG_ARCH="armv7"
        MTG_SHA256="494ee3794ed00201e5333b478236ce2f434b33f2d3445f227debe9fc386bbef0"
        ;;
    *)
        echo "Unsupported Docker target architecture: ${TARGET_ARCH}/${TARGET_VARIANT}" >&2
        exit 1
        ;;
esac

curl_https() {
    curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --tlsv1.2 "$@"
}

verify_xray_sha256() {
    # Xray publishes OpenSSL `SHA2-256= <digest>` records in .dgst assets.
    hashes="$(awk -F '= ' '
        tolower($1) == "sha2-256" || tolower($1) == "sha256" {
            if (length($2) == 64 && $2 ~ /^[[:xdigit:]]+$/) print tolower($2)
        }
    ' "$1")"
    [ "$(printf '%s\n' "$hashes" | sed '/^$/d' | wc -l)" -eq 1 ] || return 1
    # BusyBox sha256sum (used by the Alpine builder) has no GNU --status
    # option. Redirect its normal success line instead, while preserving the
    # checker exit code as the pipeline's result.
    printf '%s  %s\n' "$hashes" "$2" | sha256sum -c - >/dev/null
}

download_verified_rule() {
    url="$1"
    output="$2"
    sha256="$3"
    curl_https --retry 5 -o "$output" "$url"
    printf '%s  %s\n' "$sha256" "$output" | sha256sum -c - >/dev/null
}

MTG_VER="2.2.8"
mkdir -p build/bin
cd build/bin
XRAY_VERSION="$(../../scripts/resolve-xray-version.sh)" || {
    echo "Unable to resolve the latest Xray-core release; refusing to build a stale image." >&2
    exit 1
}
echo "Using latest Xray-core ${XRAY_VERSION}"
XRAY_ARCHIVE="Xray-linux-${ARCH}.zip"
XRAY_URL="https://github.com/XTLS/Xray-core/releases/download/${XRAY_VERSION}/${XRAY_ARCHIVE}"
curl_https --retry 5 -o "$XRAY_ARCHIVE" "$XRAY_URL"
curl_https --retry 5 -o "${XRAY_ARCHIVE}.dgst" "${XRAY_URL}.dgst"
verify_xray_sha256 "${XRAY_ARCHIVE}.dgst" "$XRAY_ARCHIVE" || {
    echo "Xray SHA-256 verification failed" >&2
    exit 1
}
unzip -tq "$XRAY_ARCHIVE" >/dev/null
unzip "$XRAY_ARCHIVE"
rm -f "$XRAY_ARCHIVE" "${XRAY_ARCHIVE}.dgst"
mv xray "xray-linux-${XRAY_NAME}"

if [ "${MTG_SUPPORTED}" = "1" ]; then
    MTG_ARCHIVE="mtg-${MTG_VER}-linux-${MTG_ARCH}.tar.gz"
    curl_https --retry 5 -o "$MTG_ARCHIVE" "https://github.com/9seconds/mtg/releases/download/v${MTG_VER}/${MTG_ARCHIVE}"
    printf '%s  %s\n' "$MTG_SHA256" "$MTG_ARCHIVE" | sha256sum -c - >/dev/null
    tar -tzf "$MTG_ARCHIVE" >/dev/null
    tar -xzf "$MTG_ARCHIVE"
    mv "mtg-${MTG_VER}-linux-${MTG_ARCH}/mtg" "mtg-linux-${MTG_NAME}" 2>/dev/null || mv mtg "mtg-linux-${MTG_NAME}"
    rm -rf "mtg-${MTG_VER}-linux-${MTG_ARCH}" "$MTG_ARCHIVE"
    chmod +x "mtg-linux-${MTG_NAME}"
else
    echo "Skipping mtg: no ${TARGET_ARCH}/${TARGET_VARIANT} artifact is published"
fi

# Routing data is read by Xray. Pin immutable release tags and SHA-256 values;
# a panel update deliberately refreshes these pins after review.
download_verified_rule "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geoip.dat" "geoip.dat" "00e3003d790c8e28cc5a177d296226dc0f630c296382abd00e6222064ecdc5a0"
download_verified_rule "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geosite.dat" "geosite.dat" "a663d9d784d01d49cf4fdd1bde073fa84f4fb831696fe098c04eda88ef886784"
download_verified_rule "https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geoip.dat" "geoip_IR.dat" "d955b8ecd3461ad904938b11b4e80b66e88a28ad9469845555cecb105536637d"
download_verified_rule "https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geosite.dat" "geosite_IR.dat" "9376772f0ddc4cbbc9dc389d1c651702ce196aba7b4c3078f45d140511f267b5"
download_verified_rule "https://github.com/runetfreedom/russia-v2ray-rules-dat/releases/download/202612080432/geoip.dat" "geoip_RU.dat" "c85eff994bec05525cbced5268fa35c5fc56d10e5a6afb72b5304742c4fa080e"
download_verified_rule "https://github.com/runetfreedom/russia-v2ray-rules-dat/releases/download/202612080432/geosite.dat" "geosite_RU.dat" "f3990c612876f94f79b58a0d08d73643a150909950f923046285fc68429f9ffc"
cd ../../
