#!/usr/bin/env sh
# Build the reproducible sing-box variant required by PHOENIX's managed
# AnyTLS, Naive, and ShadowTLS listeners.
#
# Upstream's documented default build tags omit with_v2ray_api, which the
# panel uses for its closed loopback-only traffic collector. Build the required
# feature set explicitly: QUIC for Naive UDP, Naive outbound support for emitted
# client profiles, and v2ray_api for accounting. Do not rely on upstream
# platform-default tag lists, which vary between Linux and other releases.
set -eu

SING_BOX_VERSION="${SING_BOX_VERSION:-1.14.6}"
SING_BOX_SHA256="${SING_BOX_SHA256:-46ba93259c6e3301f85a7b492aa9c061157ed215da52f1b7d73b0f4cdf9c809d}"
SING_BOX_BUILD_TAGS="${SING_BOX_BUILD_TAGS:-with_quic,with_naive_outbound,with_v2ray_api}"
# glibc creates a portable, CGO-free binary plus a colocated libcronet.so.
# musl links the matching static Cronet archive into the executable, which is
# what PHOENIX's release archives and Alpine Docker images ship.
SING_BOX_CRONET_LIBC="${SING_BOX_CRONET_LIBC:-glibc}"

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
    echo "usage: $0 OUTPUT_PATH" >&2
    exit 64
fi

OUTPUT_PATH="$1"
OUTPUT_DIR=$(dirname "$OUTPUT_PATH")
mkdir -p "$OUTPUT_DIR"
OUTPUT_PATH=$(cd "$OUTPUT_DIR" && pwd)/$(basename "$OUTPUT_PATH")
OUTPUT_DIR=$(dirname "$OUTPUT_PATH")

WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/phoenix-sing-box.XXXXXX")
cleanup() { rm -rf "$WORK_DIR"; }
trap cleanup EXIT HUP INT TERM

ARCHIVE="$WORK_DIR/sing-box.tar.gz"
SOURCE_DIR="$WORK_DIR/source"
URL="https://codeload.github.com/SagerNet/sing-box/tar.gz/refs/tags/v${SING_BOX_VERSION}"

echo "Downloading sing-box v${SING_BOX_VERSION} source"
curl --fail --location --retry 5 --retry-delay 2 --retry-all-errors --silent --show-error \
    "$URL" -o "$ARCHIVE"
printf '%s  %s\n' "$SING_BOX_SHA256" "$ARCHIVE" | sha256sum -c -

mkdir -p "$SOURCE_DIR"
tar -xzf "$ARCHIVE" -C "$SOURCE_DIR" --strip-components=1

has_build_tag() {
    wanted="$1"
    old_ifs=$IFS
    IFS=,
    set -- $SING_BOX_BUILD_TAGS
    IFS=$old_ifs
    for tag; do
        [ "$tag" = "$wanted" ] && return 0
    done
    return 1
}

remove_build_tag() {
    unwanted="$1"
    old_ifs=$IFS
    IFS=,
    set -- $SING_BOX_BUILD_TAGS
    IFS=$old_ifs
    filtered=""
    for tag; do
        [ "$tag" = "$unwanted" ] && continue
        filtered="${filtered:+$filtered,}$tag"
    done
    SING_BOX_BUILD_TAGS="$filtered"
}

append_build_tag() {
    has_build_tag "$1" || SING_BOX_BUILD_TAGS="${SING_BOX_BUILD_TAGS:+$SING_BOX_BUILD_TAGS,}$1"
}

TARGET_OS="${GOOS:-$(go env GOOS)}"
TARGET_ARCH="${GOARCH:-$(go env GOARCH)}"
TARGET_ARM="${GOARM:-$(go env GOARM)}"
case "$SING_BOX_CRONET_LIBC" in
    glibc|musl) ;;
    *)
        echo "unsupported SING_BOX_CRONET_LIBC $SING_BOX_CRONET_LIBC; use glibc or musl" >&2
        exit 64
        ;;
esac

NAIVE_OUTBOUND_SUPPORTED=false
case "$TARGET_OS/$TARGET_ARCH" in
    linux/amd64|linux/386|linux/arm64)
        NAIVE_OUTBOUND_SUPPORTED=true
        ;;
    linux/arm)
        # Cronet's published Linux ARM artifact is ARMv7. Do not package an
        # ARMv7 implementation inside a v5/v6 release where it cannot execute.
        case "$TARGET_ARM" in
            7|8|9) NAIVE_OUTBOUND_SUPPORTED=true ;;
        esac
        ;;
esac

if has_build_tag with_naive_outbound && [ "$NAIVE_OUTBOUND_SUPPORTED" != true ]; then
    echo "Naive outbound is not published for ${TARGET_OS}/${TARGET_ARCH}${TARGET_ARM:+/v$TARGET_ARM}; building the managed inbound sidecar without it" >&2
    remove_build_tag with_naive_outbound
fi

# The panel never uses Naive as an outbound, but we deliberately compile the
# client schema too. It lets CI reject a subscription shape that a bundled
# sing-box cannot parse. Cronet offers distinct build contracts for glibc and
# musl; keep them explicit instead of accidentally linking the wrong ABI.
BUILD_CGO=0
CRONET_DYNAMIC=false
if has_build_tag with_naive_outbound; then
    case "$SING_BOX_CRONET_LIBC" in
        glibc)
            append_build_tag with_purego
            CRONET_DYNAMIC=true
            ;;
        musl)
            remove_build_tag with_purego
            append_build_tag with_musl
            BUILD_CGO=1
            ;;
    esac
fi

# An unsupported target contains no Naive outbound code or Cronet library. It
# still has all managed listeners (including Naive inbound) and can serve the
# panel's subscription documents; only the irrelevant local client outbound is
# omitted. Remove stale adjacent dynamic assets on repeat builds.
if [ "$CRONET_DYNAMIC" != true ]; then
    rm -f "$OUTPUT_DIR/libcronet.so"
fi

(
    cd "$SOURCE_DIR"
    export GOTOOLCHAIN=local
    export CGO_ENABLED="$BUILD_CGO"
    go build -trimpath -tags "$SING_BOX_BUILD_TAGS" -ldflags '-s -w' -o "$OUTPUT_PATH" ./cmd/sing-box

    if [ "$CRONET_DYNAMIC" = true ]; then
        cronet_dir=$(go list -m -f '{{.Dir}}' github.com/sagernet/cronet-go)
        cronet_library="$cronet_dir/lib/${TARGET_OS}_${TARGET_ARCH}/libcronet.so"
        if [ ! -s "$cronet_library" ]; then
            echo "missing published Cronet library for ${TARGET_OS}/${TARGET_ARCH}: $cronet_library" >&2
            exit 1
        fi
        cp "$cronet_library" "$OUTPUT_DIR/libcronet.so"
        chmod 0644 "$OUTPUT_DIR/libcronet.so"
    fi
)
chmod 0755 "$OUTPUT_PATH"
test -s "$OUTPUT_PATH"
