#!/usr/bin/env sh
# Build the reproducible, CGO-free sing-box variant required by PHOENIX's
# managed AnyTLS, Naive, and ShadowTLS listeners.
#
# Upstream's documented default build tags omit with_v2ray_api, which the
# panel uses for its closed loopback-only traffic collector. Build the required
# feature set explicitly: QUIC for Naive UDP, Naive outbound support for emitted
# client profiles, and v2ray_api for accounting. Do not rely on upstream
# platform-default tag lists, which vary between Linux and other releases.
set -eu

SING_BOX_VERSION="${SING_BOX_VERSION:-1.14.12}"
SING_BOX_SHA256="${SING_BOX_SHA256:-ea288734cd179247ddf340053c51f67b3cab3fec9ef0cd5cc7a4ab16d81f2c12}"
# Naive outbound uses Cronet. with_purego keeps the sing-box executable
# portable while the matching published libcronet.so is placed beside it.
SING_BOX_BUILD_TAGS="${SING_BOX_BUILD_TAGS:-with_quic,with_naive_outbound,with_v2ray_api,with_purego}"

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
NAIVE_OUTBOUND_SUPPORTED=false
case "$TARGET_OS/$TARGET_ARCH" in
    linux/amd64|linux/386|linux/arm64)
        NAIVE_OUTBOUND_SUPPORTED=true
        ;;
    linux/arm)
        # Cronet's published Linux ARM artifact is ARMv7. Do not package an
        # ARMv7 library inside a v5/v6 release where it could not execute.
        case "$TARGET_ARM" in
            7|8|9) NAIVE_OUTBOUND_SUPPORTED=true ;;
        esac
        ;;
esac

if has_build_tag with_naive_outbound && [ "$NAIVE_OUTBOUND_SUPPORTED" != true ]; then
    echo "Naive outbound is not published for ${TARGET_OS}/${TARGET_ARCH}${TARGET_ARM:+/v$TARGET_ARM}; building the managed inbound sidecar without it" >&2
    remove_build_tag with_naive_outbound
    remove_build_tag with_purego
fi
if has_build_tag with_naive_outbound; then
    append_build_tag with_purego
fi

# The main panel has CGO enabled for SQLite. The sidecar stays CGO-free so the
# exact same pinned source can be built for every Linux release target without
# a host libc or a cross compiler. On targets with a published Cronet shared
# object, it is copied beside sing-box; Cronet searches that directory lazily
# only when a Naive outbound is instantiated.
if ! has_build_tag with_naive_outbound; then
    rm -f "$OUTPUT_DIR/libcronet.so"
fi
(
    cd "$SOURCE_DIR"
    export GOTOOLCHAIN=local
    export CGO_ENABLED=0
    go build -trimpath -tags "$SING_BOX_BUILD_TAGS" -ldflags '-s -w' -o "$OUTPUT_PATH" ./cmd/sing-box

    if has_build_tag with_naive_outbound; then
        # The Go module separates each large prebuilt Cronet artifact from the
        # binding source module. Resolve the version pinned by sing-box's own
        # go.sum rather than guessing a matching revision from the source tag.
        cronet_module="github.com/sagernet/cronet-go/lib/${TARGET_OS}_${TARGET_ARCH}"
        cronet_dir=$(go list -m -f '{{.Dir}}' "$cronet_module")
        cronet_library="$cronet_dir/libcronet.so"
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
