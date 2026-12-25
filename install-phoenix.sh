#!/bin/bash

red='\033[0;31m'
green='\033[0;32m'
blue='\033[0;34m'
yellow='\033[0;33m'
plain='\033[0m'

cur_dir=$(pwd)

# PHOENIX: this installer ships the PHOENIX panel
# from its own repository. Override PHOENIX_REPO to install a different
# fork/mirror; everything else (service name, paths, panel version) is
# untouched.
PHOENIX_REPO="${PHOENIX_REPO:-Dark-Sky07/PHOENIX}"

xui_folder="${XUI_MAIN_FOLDER:=/usr/local/x-ui}"
xui_service="${XUI_SERVICE:=/etc/systemd/system}"

# check root
[[ $EUID -ne 0 ]] && echo -e "${red}Fatal error: ${plain} Please run this script with root privilege \n " && exit 1

# Check OS and set release variable
if [[ -f /etc/os-release ]]; then
    source /etc/os-release
    release=$ID
elif [[ -f /usr/lib/os-release ]]; then
    source /usr/lib/os-release
    release=$ID
else
    echo "Failed to check the system OS, please contact the author!" >&2
    exit 1
fi
echo "The OS release is: $release"

arch() {
    case "$(uname -m)" in
        x86_64 | x64 | amd64) echo 'amd64' ;;
        i*86 | x86) echo '386' ;;
        armv8* | armv8 | arm64 | aarch64) echo 'arm64' ;;
        armv7* | armv7 | arm) echo 'armv7' ;;
        armv6* | armv6) echo 'armv6' ;;
        armv5* | armv5) echo 'armv5' ;;
        s390x) echo 's390x' ;;
        *) echo -e "${green}Unsupported CPU architecture! ${plain}" && rm -f install.sh && exit 1 ;;
    esac
}

echo "Arch: $(arch)"

# APT can be held by another administrator or unattended-upgrades. Wait for
# the dpkg frontend lock instead of aborting the whole panel update on a
# transient lock. Five minutes is long enough for a normal apt run and short
# enough to surface a stuck holder without touching its lock files.
apt_get_locked() {
    apt-get -o DPkg::Lock::Timeout=300 "$@"
}

# Remove the obsolete repository left by older PHOENIX speed-test menu
# versions before refreshing APT metadata. Ookla's packagecloud repository no
# longer publishes a Release file for current Ubuntu versions (including
# Noble), so a single stale entry makes every otherwise-valid APT install fail.
# Only that exact legacy repository is commented out; unrelated administrator
# sources remain untouched. The optional test root makes this recovery routine
# directly testable without ever editing a host's /etc/apt.
disable_legacy_ookla_speedtest_repo() {
    local apt_sources_root="/etc/apt"
    local source
    local ookla_repo_pattern='^[[:space:]]*deb(-src)?([[:space:]]+\[[^]]+\])?[[:space:]]+https?://packagecloud\.io/ookla/speedtest-cli([/[:space:]]|$)'
    local sources=()

    if [[ "${PHOENIX_APT_SOURCE_TEST:-0}" == "1" && -n "${PHOENIX_APT_SOURCES_ROOT:-}" ]]; then
        apt_sources_root="${PHOENIX_APT_SOURCES_ROOT}"
    fi

    [[ -f "${apt_sources_root}/sources.list" ]] && sources+=("${apt_sources_root}/sources.list")
    if [[ -d "${apt_sources_root}/sources.list.d" ]]; then
        shopt -s nullglob
        sources+=("${apt_sources_root}/sources.list.d/"*.list)
        shopt -u nullglob
    fi

    for source in "${sources[@]}"; do
        if grep -Eq "${ookla_repo_pattern}" "${source}"; then
            if ! sed -i -E "\;${ookla_repo_pattern}; s;^;# Disabled by PHOENIX: obsolete Ookla speedtest repository: ;" "${source}"; then
                echo -e "${red}Failed to disable the obsolete Ookla speedtest repository in ${source}.${plain}" >&2
                return 1
            fi
            echo -e "${yellow}Disabled obsolete Ookla speedtest repository in ${source}; continuing with supported OS repositories.${plain}"
        fi
    done
}

apt_refresh() {
    disable_legacy_ookla_speedtest_repo || return 1
    apt_get_locked update
}

# Simple helpers
is_ipv4() {
    [[ "$1" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] && return 0 || return 1
}
is_ipv6() {
    [[ "$1" =~ : ]] && return 0 || return 1
}
is_ip() {
    is_ipv4 "$1" || is_ipv6 "$1"
}
is_domain() {
    [[ "$1" =~ ^([A-Za-z0-9](-*[A-Za-z0-9])*\.)+(xn--[a-z0-9]{2,}|[A-Za-z]{2,})$ ]] && return 0 || return 1
}

# acme.sh's standalone server binds IPv4 by default; --listen-v6 makes it
# v6-only, which breaks HTTP-01 validation when the domain's A record points
# at this host's IPv4 (#4994). Only force IPv6 when the host has no global
# IPv4 address at all.
acme_listen_flag() {
    if ip -4 addr show scope global 2> /dev/null | grep -q "inet "; then
        echo ""
    else
        echo "--listen-v6"
    fi
}

# Port helpers
is_port_in_use() {
    local port="$1"
    if command -v ss > /dev/null 2>&1; then
        ss -ltn 2> /dev/null | awk -v p=":${port}$" '$4 ~ p {exit 0} END {exit 1}'
        return
    fi
    if command -v netstat > /dev/null 2>&1; then
        netstat -lnt 2> /dev/null | awk -v p=":${port} " '$4 ~ p {exit 0} END {exit 1}'
        return
    fi
    if command -v lsof > /dev/null 2>&1; then
        lsof -nP -iTCP:${port} -sTCP:LISTEN > /dev/null 2>&1 && return 0
    fi
    return 1
}

retry_pkg_cmd() {
    if "$@"; then
        return 0
    fi
    echo -e "${yellow}Package manager step failed; retrying in 3s...${plain}"
    sleep 3
    if "$@"; then
        return 0
    fi
    echo -e "${red}Package installation failed. If on a restricted network, check DNS/mirror configuration and retry.${plain}"
    return 1
}

install_base() {
    retry_pkg_cmd _install_base_once
}

_install_base_once() {
    case "${release}" in
        ubuntu | debian | armbian)
            apt_refresh && apt_get_locked install -y -q cron curl tar tzdata socat ca-certificates openssl unzip iproute2 procps kmod psmisc coreutils findutils grep gawk python3 sudo
            ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            dnf -y update && dnf install -y -q cronie curl tar tzdata socat ca-certificates openssl unzip iproute procps-ng kmod psmisc gawk python3 sudo
            ;;
        centos)
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum -y update && yum install -y cronie curl tar tzdata socat ca-certificates openssl unzip iproute procps kmod psmisc gawk python3 sudo
            else
                dnf -y update && dnf install -y -q cronie curl tar tzdata socat ca-certificates openssl unzip iproute procps-ng kmod psmisc gawk python3 sudo
            fi
            ;;
        arch | manjaro | parch)
            pacman -Syu && pacman -Syu --noconfirm cronie curl tar tzdata socat ca-certificates openssl unzip iproute2 procps kmod psmisc gawk python sudo
            ;;
        opensuse-tumbleweed | opensuse-leap)
            zypper refresh && zypper -q install -y cron curl tar timezone socat ca-certificates openssl unzip iproute2 procps kmod psmisc gawk python3 sudo
            ;;
        alpine)
            apk update && apk add dcron curl tar tzdata socat ca-certificates openssl unzip iproute2 procps kmod psmisc gawk python3 sudo
            ;;
        *)
            apt_refresh && apt_get_locked install -y -q cron curl tar tzdata socat ca-certificates openssl unzip iproute2 procps kmod psmisc coreutils findutils grep gawk python3 sudo
            ;;
    esac
}

# Verify every command the installer and the panel rely on. install_base is
# idempotent, so a second pass repairs hosts where a minimal image shipped
# without one of these tools. PostgreSQL client tools are checked separately
# because they are needed for in-panel backup/restore and incident tooling.
verify_runtime_prerequisites() {
    local required_commands=(bash curl tar unzip openssl socat crontab ip ss sysctl modprobe sha256sum mktemp find grep sed awk python3 sudo)
    local missing=() command_name
    for command_name in "${required_commands[@]}"; do
        command -v "$command_name" > /dev/null 2>&1 || missing+=("$command_name")
    done

    if [[ ${#missing[@]} -gt 0 ]]; then
        echo -e "${yellow}Installing missing runtime prerequisites: ${missing[*]}${plain}"
        install_base || return 1
        missing=()
        for command_name in "${required_commands[@]}"; do
            command -v "$command_name" > /dev/null 2>&1 || missing+=("$command_name")
        done
        if [[ ${#missing[@]} -gt 0 ]]; then
            echo -e "${red}These required commands are still unavailable: ${missing[*]}${plain}"
            return 1
        fi
    fi

    if ! command -v psql > /dev/null 2>&1 || ! command -v pg_dump > /dev/null 2>&1 || ! command -v pg_restore > /dev/null 2>&1; then
        ensure_pg_client || {
            echo -e "${red}PostgreSQL client tools (psql/pg_dump/pg_restore) could not be installed.${plain}"
            return 1
        }
    fi
    echo -e "${green}Runtime prerequisites checked: commands and PostgreSQL client tools are available.${plain}"
}

# Read the API port only from a complete rendered Xray configuration. On a
# fresh installation the panel writes this file asynchronously after systemd or
# OpenRC has accepted the service, so an initial missing file is a pending
# startup state rather than an immediate runtime failure.
read_xray_api_port() {
    local config_path="$1"
    python3 - "$config_path" <<'PY'
import json
import sys

try:
    with open(sys.argv[1], encoding="utf-8") as handle:
        config = json.load(handle)
    port = next(
        inbound.get("port")
        for inbound in config.get("inbounds", [])
        if isinstance(inbound, dict) and inbound.get("tag") == "api"
    )
    if not isinstance(port, int) or not 1 <= port <= 65535:
        raise ValueError("invalid API port")
except Exception:
    raise SystemExit(1)
print(port)
PY
}

# Do not report a fresh install as healthy merely because systemd/OpenRC accepted
# the process. Xray's loopback API is required for panel reconciliation and
# traffic accounting. A new panel needs a brief startup window to render
# config.json and launch the managed core, so wait for both instead of sampling
# the file once immediately after service start.
show_runtime_failure_diagnostics() {
    local config_path="${xui_folder}/bin/config.json"
    echo -e "${yellow}Runtime diagnostics (the panel configuration itself is not printed):${plain}"
    if [[ "${release}" == "alpine" ]]; then
        rc-service x-ui status 2>&1 || true
    else
        systemctl status x-ui.service --no-pager --full 2>&1 || true
        journalctl -u x-ui.service -n 80 --no-pager 2>&1 || true
    fi
    if [[ ! -s "${config_path}" ]]; then
        echo -e "${yellow}No generated Xray configuration exists at ${config_path}.${plain}"
    elif ! read_xray_api_port "${config_path}" > /dev/null 2>&1; then
        echo -e "${yellow}The generated Xray configuration at ${config_path} is incomplete or invalid JSON.${plain}"
    fi
}

verify_started_panel_runtime() {
    local config_path port attempt
    if ! command -v python3 >/dev/null 2>&1; then
        echo -e "${red}Python 3 is required to validate the Xray API listener.${plain}"
        return 1
    fi
    config_path="${xui_folder}/bin/config.json"
    for attempt in {1..60}; do
        if [[ "$release" == "alpine" ]]; then
            rc-service x-ui status >/dev/null 2>&1 || {
                echo -e "${red}x-ui service stopped while waiting for the Xray API listener.${plain}"
                return 1
            }
        else
            systemctl is-active --quiet x-ui || {
                echo -e "${red}x-ui service stopped while waiting for the Xray API listener.${plain}"
                return 1
            }
        fi
        port="$(read_xray_api_port "$config_path" 2>/dev/null || true)"
        if [[ "$port" =~ ^[0-9]+$ ]] && (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null; then
            echo -e "${green}Verified Xray API listener on 127.0.0.1:${port}.${plain}"
            return 0
        fi
        sleep 1
    done
    echo -e "${red}Xray API/config did not become ready within 60 seconds (${config_path}).${plain}"
    return 1
}

gen_random_string() {
    local length="$1"
    openssl rand -base64 $((length * 2)) \
        | tr -dc 'a-zA-Z0-9' \
        | head -c "$length"
}

ensure_openvpn_tun() {
    # PHOENIX launches one openvpn process per enabled inbound. There is no
    # useful global openvpn.service to enable; the kernel TUN device is the
    # runtime prerequisite that must exist before x-ui can start a daemon.
    if [[ ! -e /dev/net/tun ]]; then
        mkdir -p /dev/net
        if command -v modprobe > /dev/null 2>&1; then
            modprobe tun > /dev/null 2>&1 || true
        fi
    fi

    if [[ ! -c /dev/net/tun ]]; then
        echo -e "${red}OpenVPN is installed, but /dev/net/tun is unavailable. Load the tun kernel module or expose the TUN device (and NET_ADMIN in Docker) before using OpenVPN inbounds.${plain}"
        return 1
    fi
    echo -e "${green}OpenVPN TUN device is ready: /dev/net/tun${plain}"
}

install_openvpn() {
    if command -v openvpn > /dev/null 2>&1; then
        echo -e "${green}OpenVPN is already installed: $(command -v openvpn)${plain}"
    else
        echo -e "${green}Installing OpenVPN for OpenVPN inbounds...${plain}"
        case "${release}" in
            ubuntu | debian | armbian | linuxmint)
                if ! apt_refresh || ! apt_get_locked install -y -q openvpn; then
                    echo -e "${red}Failed to install the 'openvpn' package with apt.${plain}"
                    return 1
                fi
                ;;
            fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
                if ! dnf install -y -q openvpn; then
                    echo -e "${red}Failed to install the 'openvpn' package with dnf.${plain}"
                    return 1
                fi
                ;;
            centos)
                if [[ "${VERSION_ID}" =~ ^7 ]]; then
                    if ! yum install -y openvpn; then
                        echo -e "${red}Failed to install the 'openvpn' package with yum.${plain}"
                        return 1
                    fi
                else
                    if ! dnf install -y -q openvpn; then
                        echo -e "${red}Failed to install the 'openvpn' package with dnf.${plain}"
                        return 1
                    fi
                fi
                ;;
            arch | manjaro | parch)
                if ! pacman -S --noconfirm openvpn; then
                    echo -e "${red}Failed to install the 'openvpn' package with pacman.${plain}"
                    return 1
                fi
                ;;
            opensuse-tumbleweed | opensuse-leap)
                if ! zypper --non-interactive install openvpn; then
                    echo -e "${red}Failed to install the 'openvpn' package with zypper.${plain}"
                    return 1
                fi
                ;;
            alpine)
                if ! apk add --no-cache openvpn; then
                    echo -e "${red}Failed to install the 'openvpn' package with apk.${plain}"
                    return 1
                fi
                ;;
            *)
                echo -e "${red}Could not identify a supported package manager for OpenVPN. Install the 'openvpn' package manually, then rerun the installer.${plain}"
                return 1
                ;;
        esac
    fi

    if ! command -v openvpn > /dev/null 2>&1; then
        echo -e "${red}OpenVPN installation did not complete. The panel cannot serve OpenVPN inbounds without the 'openvpn' binary.${plain}"
        return 1
    fi
    if ! openvpn --version > /dev/null 2>&1; then
        echo -e "${red}The 'openvpn' command was found but could not execute. Repair the package before continuing.${plain}"
        return 1
    fi
    if ! ensure_openvpn_tun; then
        return 1
    fi
    echo -e "${green}OpenVPN prerequisite is ready: $(openvpn --version 2>/dev/null | head -1)${plain}"
}

install_l2tp_ipsec() {
    # L2TP/IPsec is deliberately managed as two foreground daemons by x-ui.
    # Install the binaries plus PPP and iptables, then fail early when the
    # kernel PPP device cannot be prepared instead of exposing a dead inbound.
    local packages="strongswan xl2tpd ppp iptables iproute2"
    echo -e "${green}Installing strongSwan/xl2tpd/PPP for L2TP/IPsec inbounds...${plain}"
    case "${release}" in
        ubuntu | debian | armbian | linuxmint)
            apt_refresh && apt_get_locked install -y -q $packages || return 1
            ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            dnf install -y -q $packages || return 1
            ;;
        centos)
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum install -y $packages || return 1
            else
                dnf install -y -q $packages || return 1
            fi
            ;;
        arch | manjaro | parch)
            pacman -S --noconfirm $packages || return 1
            ;;
        opensuse-tumbleweed | opensuse-leap)
            zypper --non-interactive install $packages || return 1
            ;;
        alpine)
            apk add --no-cache $packages || return 1
            ;;
        *)
            echo -e "${red}Could not identify a supported package manager for L2TP/IPsec. Install strongswan, xl2tpd, ppp, iptables, and iproute2 manually.${plain}"
            return 1
            ;;
    esac

    for command_name in ipsec xl2tpd pppd iptables sysctl; do
        if ! command -v "$command_name" > /dev/null 2>&1; then
            echo -e "${red}L2TP/IPsec prerequisite is missing: $command_name${plain}"
            return 1
        fi
    done

    # PHOENIX starts isolated foreground daemon instances with per-inbound
    # configuration. Package post-install scripts may have enabled their
    # system-wide services, which would otherwise keep UDP 1701 or IKE ports
    # occupied and make the managed instance fail with address-in-use.
    if command -v systemctl > /dev/null 2>&1; then
        for service_name in xl2tpd strongswan-starter strongswan; do
            systemctl disable --now "$service_name" > /dev/null 2>&1 || true
        done
    fi

    if [[ ! -e /dev/ppp ]]; then
        if command -v modprobe > /dev/null 2>&1; then
            modprobe ppp_generic > /dev/null 2>&1 || true
        fi
    fi
    if [[ ! -c /dev/ppp ]]; then
        mkdir -p /dev
        # Linux PPP uses char device major 108, minor 0. mknod may be denied
        # by a restricted container; in that case the explicit diagnostic is
        # more useful than a later xl2tpd startup failure.
        mknod /dev/ppp c 108 0 > /dev/null 2>&1 || true
    fi
    if [[ ! -c /dev/ppp ]]; then
        echo -e "${red}L2TP/IPsec needs /dev/ppp. Load ppp_generic or expose /dev/ppp (and NET_ADMIN in Docker).${plain}"
        return 1
    fi
    echo -e "${green}L2TP/IPsec prerequisites are ready: $(ipsec --version 2>/dev/null | head -1)${plain}"
}

build_pptpd_from_source() {
    local build_root tarball
    build_root="$(mktemp -d /tmp/phoenix-pptpd.XXXXXX)" || return 1
    tarball="${build_root}/pptpd-1.5.0.tar.gz"
    if ! curl -fsSL --retry 3 https://codeload.github.com/quozl/pptpd/tar.gz/refs/tags/1.5.0 -o "$tarball"; then
        rm -rf "$build_root"
        return 1
    fi
    if ! echo "b758572f579295dadb19eb8f65bd3dff8348a264cba24aca6b57d3afed8ddcaa  $tarball" | sha256sum -c - >/dev/null; then
        echo -e "${red}PPTP source archive checksum verification failed.${plain}"
        rm -rf "$build_root"
        return 1
    fi
    mkdir -p "${build_root}/src" || { rm -rf "$build_root"; return 1; }
    tar -xzf "$tarball" -C "${build_root}/src" --strip-components=1 || { rm -rf "$build_root"; return 1; }
    # The upstream logwtmp plugin is optional and depends on libc APIs absent on musl.
    # Use musl's getopt declarations and the modern name for the MSG_TRYHARD flag.
    sed -i 's/^subdirs = plugins$/subdirs =/' "${build_root}/src/Makefile.am" || { rm -rf "$build_root"; return 1; }
    sed -i 's/inststr.c getopt.c getopt1.c/inststr.c/' "${build_root}/src/Makefile.am" || { rm -rf "$build_root"; return 1; }
    sed -i 's|#include "our_getopt.h"|#include <getopt.h>|' "${build_root}/src/pptpd.c" "${build_root}/src/bcrelay.c" || { rm -rf "$build_root"; return 1; }
    sed -i 's/MSG_DONTWAIT|MSG_TRYHARD/MSG_DONTWAIT|MSG_CONFIRM/' "${build_root}/src/bcrelay.c" || { rm -rf "$build_root"; return 1; }
    (
        cd "${build_root}/src" || exit 1
        autoreconf -fi && ./configure --prefix=/usr --sbindir=/usr/sbin --sysconfdir=/etc && make -j2 && make install
    ) || { rm -rf "$build_root"; return 1; }
    rm -rf "$build_root"
    command -v pptpd >/dev/null 2>&1
}

install_pppvpn() {
    # SSTP/PPTP are served by foreground daemons managed by PHOENIX. Install
    # their PPP/kernel/firewall prerequisites here rather than relying on
    # distro services that can pre-bind the daemon ports.
    local packages python_bin python_version sstp_version runtime_dir
    echo -e "${green}Installing SSTP/PPTP and PPP prerequisites...${plain}"
    case "${release}" in
        ubuntu | debian | armbian | linuxmint)
            packages="pptpd ppp iptables iproute2 python3 python3-venv python3-dev build-essential"
            apt_refresh && apt_get_locked install -y -q $packages || return 1
            ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            packages="pptpd ppp iptables iproute python3 python3-pip python3-devel gcc"
            dnf install -y -q $packages || return 1
            ;;
        centos)
            packages="pptpd ppp iptables iproute python3 python3-pip python3-devel gcc"
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum install -y $packages || return 1
            else
                dnf install -y -q $packages || return 1
            fi
            ;;
        arch | manjaro | parch)
            packages="pptpd ppp iptables iproute2 python python-pip base-devel"
            pacman -S --noconfirm $packages || return 1
            ;;
        opensuse-tumbleweed | opensuse-leap)
            packages="pptpd ppp iptables iproute2 python3 python3-pip python3-devel gcc"
            zypper --non-interactive install $packages || return 1
            ;;
        alpine)
            packages="ppp iptables iproute2 python3 py3-pip python3-dev build-base autoconf automake curl"
            apk add --no-cache $packages || return 1
            build_pptpd_from_source || {
                echo -e "${red}Failed to build the pinned PPTP daemon for this Alpine host.${plain}"
                return 1
            }
            ;;
        *)
            echo -e "${red}Unsupported package manager for SSTP/PPTP. Install pptpd, pppd, iptables, iproute2, Python 3, Python headers, and a C compiler manually.${plain}"
            return 1
            ;;
    esac

    python_bin="$(command -v python3 2>/dev/null)"
    if [[ -z "$python_bin" ]]; then
        echo -e "${red}SSTP requires Python 3; python3 was not installed.${plain}"
        return 1
    fi
    python_version="$($python_bin -c 'import sys; print("%d.%d" % sys.version_info[:2])' 2>/dev/null)" || return 1
    if "$python_bin" -c 'import sys; sys.exit(0 if sys.version_info >= (3, 12) else 1)' >/dev/null 2>&1; then
        sstp_version="0.7.2"
    else
        # Upstream 0.7.x now requires Python 3.12. Keep older supported
        # distributions installable with the last release that supports their
        # system Python; newer systems always get the maintained 0.7.2 line.
        sstp_version="0.6.0"
        echo -e "${yellow}Python ${python_version} detected; using sstp-server ${sstp_version} (0.7.2 requires Python 3.12+).${plain}"
    fi

    runtime_dir="/opt/phoenix/pppvpn-sstp"
    mkdir -p "$(dirname "$runtime_dir")" || return 1
    if [[ -x "${runtime_dir}/bin/python" ]]; then
        local existing_python
        existing_python="$("${runtime_dir}/bin/python" -c 'import sys; print("%d.%d" % sys.version_info[:2])' 2>/dev/null)" || existing_python=""
        if [[ "$existing_python" != "$python_version" ]]; then
            rm -rf "$runtime_dir" || return 1
        fi
    fi
    if [[ ! -x "${runtime_dir}/bin/python" ]]; then
        "$python_bin" -m venv "$runtime_dir" || {
            echo -e "${red}Could not create the isolated SSTP Python environment.${plain}"
            return 1
        }
    fi
    "${runtime_dir}/bin/python" -m pip install --disable-pip-version-check --upgrade pip setuptools wheel || return 1
    "${runtime_dir}/bin/python" -m pip install --disable-pip-version-check --no-cache-dir "sstp-server==${sstp_version}" || {
        echo -e "${red}Failed to install sstp-server ${sstp_version}.${plain}"
        return 1
    }
    ln -sf "${runtime_dir}/bin/sstpd" /usr/local/bin/sstpd || return 1

    for command_name in pptpd pppd iptables ip sysctl sstpd; do
        if ! command -v "$command_name" >/dev/null 2>&1; then
            echo -e "${red}SSTP/PPTP prerequisite is missing: $command_name${plain}"
            return 1
        fi
    done
    if ! sstpd --help >/dev/null 2>&1; then
        echo -e "${red}The installed sstpd executable failed its startup check.${plain}"
        return 1
    fi

    # PHOENIX owns these instances; stop package-managed services so they do
    # not occupy TCP/1723 or race with the per-inbound foreground process.
    if command -v systemctl >/dev/null 2>&1; then
        for service_name in pptpd sstpd; do
            systemctl disable --now "$service_name" >/dev/null 2>&1 || true
        done
    fi
    if command -v rc-service >/dev/null 2>&1; then
        rc-service pptpd stop >/dev/null 2>&1 || true
        rc-update del pptpd default >/dev/null 2>&1 || true
    fi

    if [[ ! -c /dev/ppp ]]; then
        if command -v modprobe >/dev/null 2>&1; then
            modprobe ppp_generic >/dev/null 2>&1 || true
        fi
        mkdir -p /dev
        mknod /dev/ppp c 108 0 >/dev/null 2>&1 || true
    fi
    if [[ ! -c /dev/ppp ]]; then
        echo -e "${red}SSTP/PPTP needs /dev/ppp. Load ppp_generic or expose /dev/ppp (and NET_ADMIN in Docker).${plain}"
        return 1
    fi
    echo -e "${green}SSTP/PPTP prerequisites are ready (sstp-server ${sstp_version}; pptpd: $(command -v pptpd)).${plain}"
}

install_postgres_local() {
    local pg_user pg_pass
    pg_pass=$(gen_random_string 24)
    local pg_db="xui"
    local pg_host="127.0.0.1"
    local pg_port="5432"

    case "${release}" in
        ubuntu | debian | armbian)
            apt_refresh >&2 && apt_get_locked install -y -q postgresql >&2 || return 1
            ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            dnf install -y -q postgresql-server postgresql-contrib >&2 || return 1
            [[ -d /var/lib/pgsql/data && -f /var/lib/pgsql/data/PG_VERSION ]] || postgresql-setup --initdb >&2 || return 1
            ;;
        centos)
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum install -y postgresql-server postgresql-contrib >&2 || return 1
            else
                dnf install -y -q postgresql-server postgresql-contrib >&2 || return 1
            fi
            [[ -d /var/lib/pgsql/data && -f /var/lib/pgsql/data/PG_VERSION ]] || postgresql-setup --initdb >&2 || return 1
            ;;
        arch | manjaro | parch)
            pacman -Syu --noconfirm postgresql >&2 || return 1
            if [[ ! -f /var/lib/postgres/data/PG_VERSION ]]; then
                sudo -u postgres initdb -D /var/lib/postgres/data >&2 || return 1
            fi
            ;;
        opensuse-tumbleweed | opensuse-leap)
            zypper -q install -y postgresql-server postgresql-contrib >&2 || return 1
            if [[ ! -f /var/lib/pgsql/data/PG_VERSION ]]; then
                install -d -o postgres -g postgres -m 700 /var/lib/pgsql/data >&2 || return 1
                su - postgres -c "initdb -D /var/lib/pgsql/data" >&2 || return 1
            fi
            ;;
        alpine)
            apk add --no-cache postgresql postgresql-contrib >&2 || return 1
            if [[ ! -f /var/lib/postgresql/data/PG_VERSION ]]; then
                /etc/init.d/postgresql setup >&2 || return 1
            fi
            rc-update add postgresql default >&2 2> /dev/null || true
            rc-service postgresql start >&2 || return 1
            ;;
        *)
            echo -e "${red}Unsupported distro for automatic PostgreSQL install: ${release}${plain}" >&2
            return 1
            ;;
    esac

    if [[ "${release}" != "alpine" ]]; then
        systemctl enable --now postgresql >&2 || return 1
    fi

    # Wait briefly for the server to accept connections.
    local i
    for i in 1 2 3 4 5; do
        sudo -u postgres psql -tAc 'SELECT 1' > /dev/null 2>&1 && break
        sleep 1
    done

    local existing_owner=""
    existing_owner=$(sudo -u postgres psql -tAc \
        "SELECT pg_catalog.pg_get_userbyid(datdba) FROM pg_database WHERE datname='${pg_db}'" 2> /dev/null \
        | tr -d '[:space:]')
    if [[ -n "${existing_owner}" && "${existing_owner}" != "postgres" ]]; then
        pg_user="${existing_owner}"
    else
        pg_user=$(gen_random_string 8)
    fi

    # Idempotent role/db creation. Identifiers are double-quoted because a
    # random username may start with a digit, which Postgres rejects unquoted.
    sudo -u postgres psql -tAc "SELECT 1 FROM pg_roles WHERE rolname='${pg_user}'" 2> /dev/null \
        | grep -q 1 \
        || sudo -u postgres psql -c "CREATE USER \"${pg_user}\" WITH PASSWORD '${pg_pass}';" >&2 || return 1

    sudo -u postgres psql -tAc "SELECT 1 FROM pg_database WHERE datname='${pg_db}'" 2> /dev/null \
        | grep -q 1 \
        || sudo -u postgres psql -c "CREATE DATABASE \"${pg_db}\" OWNER \"${pg_user}\";" >&2 || return 1

    sudo -u postgres psql -c "ALTER USER \"${pg_user}\" WITH PASSWORD '${pg_pass}';" >&2 || return 1

    local pg_pass_enc
    pg_pass_enc=$(printf '%s' "${pg_pass}" | sed -e 's/%/%25/g' -e 's/:/%3A/g' -e 's/@/%40/g' -e 's|/|%2F|g' -e 's/?/%3F/g' -e 's/#/%23/g')

    if [[ -n "${PG_CRED_FILE:-}" ]]; then
        local prev_umask
        prev_umask=$(umask)
        umask 077
        if ! cat > "${PG_CRED_FILE}" << EOF; then
PG_USER=${pg_user}
PG_PASS=${pg_pass}
PG_HOST=${pg_host}
PG_PORT=${pg_port}
PG_DB=${pg_db}
EOF
            umask "${prev_umask}"
            echo -e "${red}Failed to write PostgreSQL credentials to ${PG_CRED_FILE}${plain}" >&2
            return 1
        fi
        umask "${prev_umask}"
    fi

    echo "postgres://${pg_user}:${pg_pass_enc}@${pg_host}:${pg_port}/${pg_db}?sslmode=disable"
    return 0
}

ensure_pg_client() {
    if command -v psql > /dev/null 2>&1 && command -v pg_dump > /dev/null 2>&1 && command -v pg_restore > /dev/null 2>&1; then
        return 0
    fi
    echo -e "${yellow}Installing PostgreSQL client tools (pg_dump/pg_restore) for in-panel backup...${plain}" >&2
    case "${release}" in
        ubuntu | debian | armbian)
            apt_refresh >&2 && apt_get_locked install -y -q postgresql-client >&2 || return 1
            ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            dnf install -y -q postgresql >&2 || return 1
            ;;
        centos)
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum install -y postgresql >&2 || return 1
            else
                dnf install -y -q postgresql >&2 || return 1
            fi
            ;;
        arch | manjaro | parch)
            pacman -Sy --noconfirm postgresql >&2 || return 1
            ;;
        opensuse-tumbleweed | opensuse-leap)
            zypper -q install -y postgresql >&2 || return 1
            ;;
        alpine)
            apk add --no-cache postgresql-client >&2 || return 1
            ;;
        *)
            return 1
            ;;
    esac
    command -v psql > /dev/null 2>&1 && command -v pg_dump > /dev/null 2>&1 && command -v pg_restore > /dev/null 2>&1
}

# acme.sh runs with root privileges when issuing and renewing certificates.
# Fetch a pinned, checksummed source archive rather than executing a mutable
# network response. Automatic self-upgrades are disabled so renewals continue
# to run the reviewed version until PHOENIX pins a new checksum.
PHOENIX_ACME_VERSION="3.1.7"
PHOENIX_ACME_SHA256="1b674f31aab8844e0ed770d4a5907a777d259f58b476c5f9334cc846832081e7"

install_pinned_acme() {
    local work_dir archive source_dir tool
    for tool in mktemp curl sha256sum tar; do
        if ! command -v "${tool}" >/dev/null 2>&1; then
            echo -e "${red}Missing required command for acme.sh installation: ${tool}.${plain}" >&2
            return 1
        fi
    done

    work_dir="$(mktemp -d "${TMPDIR:-/tmp}/phoenix-acme.XXXXXX")" || return 1
    archive="${work_dir}/acme.sh.tar.gz"
    source_dir="${work_dir}/source"

    if ! curl -4fL --retry 3 --connect-timeout 15 --proto '=https' --tlsv1.2 \
        -o "${archive}" "https://codeload.github.com/acmesh-official/acme.sh/tar.gz/refs/tags/${PHOENIX_ACME_VERSION}" &&
        ! curl -fL --retry 3 --connect-timeout 15 --proto '=https' --tlsv1.2 \
            -o "${archive}" "https://codeload.github.com/acmesh-official/acme.sh/tar.gz/refs/tags/${PHOENIX_ACME_VERSION}"; then
        echo -e "${red}Failed to download the pinned acme.sh archive.${plain}" >&2
        rm -rf "${work_dir}"
        return 1
    fi
    if ! printf '%s  %s\n' "${PHOENIX_ACME_SHA256}" "${archive}" | sha256sum -c - >/dev/null 2>&1; then
        echo -e "${red}The acme.sh archive checksum did not match.${plain}" >&2
        rm -rf "${work_dir}"
        return 1
    fi
    if ! mkdir -p "${source_dir}" || ! tar -xzf "${archive}" -C "${source_dir}" --strip-components=1 || [[ ! -s "${source_dir}/acme.sh" ]]; then
        echo -e "${red}Failed to prepare the verified acme.sh source.${plain}" >&2
        rm -rf "${work_dir}"
        return 1
    fi
    # acme.sh copies itself and helper directories using paths relative to CWD,
    # so invoke --install from inside the extracted source directory.
    if ! (cd "${source_dir}" && bash ./acme.sh --install --auto-upgrade 0); then
        echo -e "${red}Installation of acme.sh failed.${plain}" >&2
        rm -rf "${work_dir}"
        return 1
    fi
    rm -rf "${work_dir}"
    return 0
}

install_acme() {
    echo -e "${green}Installing acme.sh for SSL certificate management...${plain}"
    cd ~ || return 1
    install_pinned_acme
    if [ $? -ne 0 ]; then
        echo -e "${red}Failed to install acme.sh${plain}"
        return 1
    else
        echo -e "${green}acme.sh installed successfully${plain}"
    fi
    return 0
}

setup_ssl_certificate() {
    local domain="$1"
    local server_ip="$2"
    local existing_port="$3"
    local existing_webBasePath="$4"

    echo -e "${green}Setting up SSL certificate...${plain}"

    # Check if acme.sh is installed
    if ! command -v ~/.acme.sh/acme.sh &> /dev/null; then
        install_acme
        if [ $? -ne 0 ]; then
            echo -e "${yellow}Failed to install acme.sh, skipping SSL setup${plain}"
            return 1
        fi
    fi

    # Create certificate directory
    local certPath="/root/cert/${domain}"
    mkdir -p "$certPath"

    # Issue certificate
    echo -e "${green}Issuing SSL certificate for ${domain}...${plain}"
    echo -e "${yellow}Note: Port 80 must be open and accessible from the internet${plain}"

    ~/.acme.sh/acme.sh --set-default-ca --server letsencrypt --force > /dev/null 2>&1
    ~/.acme.sh/acme.sh --issue -d ${domain} $(acme_listen_flag) --standalone --httpport 80 --force

    if [ $? -ne 0 ]; then
        echo -e "${yellow}Failed to issue certificate for ${domain}${plain}"
        echo -e "${yellow}Please ensure port 80 is open and try again later with: x-ui${plain}"
        rm -rf ~/.acme.sh/${domain} ~/.acme.sh/${domain}_ecc 2> /dev/null
        rm -rf "$certPath" 2> /dev/null
        return 1
    fi

    # Install certificate
    ~/.acme.sh/acme.sh --installcert -d ${domain} \
        --key-file /root/cert/${domain}/privkey.pem \
        --fullchain-file /root/cert/${domain}/fullchain.pem \
        --reloadcmd "systemctl restart x-ui" > /dev/null 2>&1

    if [ $? -ne 0 ]; then
        echo -e "${yellow}Failed to install certificate${plain}"
        return 1
    fi

    # Enable auto-renew
    ~/.acme.sh/acme.sh --upgrade --auto-upgrade > /dev/null 2>&1
    # Secure permissions: private key readable only by owner
    chmod 600 $certPath/privkey.pem 2> /dev/null
    chmod 644 $certPath/fullchain.pem 2> /dev/null

    # Set certificate for panel
    local webCertFile="/root/cert/${domain}/fullchain.pem"
    local webKeyFile="/root/cert/${domain}/privkey.pem"

    if [[ -f "$webCertFile" && -f "$webKeyFile" ]]; then
        ${xui_folder}/x-ui cert -webCert "$webCertFile" -webCertKey "$webKeyFile" > /dev/null 2>&1
        echo -e "${green}SSL certificate installed and configured successfully!${plain}"
        return 0
    else
        echo -e "${yellow}Certificate files not found${plain}"
        return 1
    fi
}

# Issue Let's Encrypt IP certificate with shortlived profile (~6 days validity)
# Requires acme.sh and port 80 open for HTTP-01 challenge
setup_ip_certificate() {
    local ipv4="$1"
    local ipv6="$2" # optional

    echo -e "${green}Setting up Let's Encrypt IP certificate (shortlived profile)...${plain}"
    echo -e "${yellow}Note: IP certificates are valid for ~6 days and will auto-renew.${plain}"
    echo -e "${yellow}Default listener is port 80. If you choose another port, ensure external port 80 forwards to it.${plain}"

    # Check for acme.sh
    if ! command -v ~/.acme.sh/acme.sh &> /dev/null; then
        install_acme
        if [ $? -ne 0 ]; then
            echo -e "${red}Failed to install acme.sh${plain}"
            return 1
        fi
    fi

    # Validate IP address
    if [[ -z "$ipv4" ]]; then
        echo -e "${red}IPv4 address is required${plain}"
        return 1
    fi

    if ! is_ipv4 "$ipv4"; then
        echo -e "${red}Invalid IPv4 address: $ipv4${plain}"
        return 1
    fi

    # Create certificate directory
    local certDir="/root/cert/ip"
    mkdir -p "$certDir"

    # Build domain arguments
    local domain_args="-d ${ipv4}"
    if [[ -n "$ipv6" ]] && is_ipv6 "$ipv6"; then
        domain_args="${domain_args} -d ${ipv6}"
        echo -e "${green}Including IPv6 address: ${ipv6}${plain}"
    fi

    # Set reload command for auto-renewal (add || true so it doesn't fail during first install)
    local reloadCmd="systemctl restart x-ui 2>/dev/null || rc-service x-ui restart 2>/dev/null || true"

    # Choose port for HTTP-01 listener (default 80, prompt override)
    local WebPort=""
    read -rp "Port to use for ACME HTTP-01 listener (default 80): " WebPort
    WebPort="${WebPort:-80}"
    if ! [[ "${WebPort}" =~ ^[0-9]+$ ]] || ((WebPort < 1 || WebPort > 65535)); then
        echo -e "${red}Invalid port provided. Falling back to 80.${plain}"
        WebPort=80
    fi
    echo -e "${green}Using port ${WebPort} for standalone validation.${plain}"
    if [[ "${WebPort}" -ne 80 ]]; then
        echo -e "${yellow}Reminder: Let's Encrypt still connects on port 80; forward external port 80 to ${WebPort}.${plain}"
    fi

    # Ensure chosen port is available
    while true; do
        if is_port_in_use "${WebPort}"; then
            echo -e "${yellow}Port ${WebPort} is in use.${plain}"

            local alt_port=""
            read -rp "Enter another port for acme.sh standalone listener (leave empty to abort): " alt_port
            alt_port="${alt_port// /}"
            if [[ -z "${alt_port}" ]]; then
                echo -e "${red}Port ${WebPort} is busy; cannot proceed.${plain}"
                return 1
            fi
            if ! [[ "${alt_port}" =~ ^[0-9]+$ ]] || ((alt_port < 1 || alt_port > 65535)); then
                echo -e "${red}Invalid port provided.${plain}"
                return 1
            fi
            WebPort="${alt_port}"
            continue
        else
            echo -e "${green}Port ${WebPort} is free and ready for standalone validation.${plain}"
            break
        fi
    done

    # Issue certificate with shortlived profile
    echo -e "${green}Issuing IP certificate for ${ipv4}...${plain}"
    ~/.acme.sh/acme.sh --set-default-ca --server letsencrypt --force > /dev/null 2>&1

    ~/.acme.sh/acme.sh --issue \
        ${domain_args} \
        --standalone \
        --server letsencrypt \
        --certificate-profile shortlived \
        --days 6 \
        --httpport ${WebPort} \
        --force

    if [ $? -ne 0 ]; then
        echo -e "${red}Failed to issue IP certificate${plain}"
        echo -e "${yellow}Please ensure port ${WebPort} is reachable (or forwarded from external port 80)${plain}"
        # Cleanup acme.sh data for both IPv4 and IPv6 if specified
        rm -rf ~/.acme.sh/${ipv4} ~/.acme.sh/${ipv4}_ecc 2> /dev/null
        [[ -n "$ipv6" ]] && rm -rf ~/.acme.sh/${ipv6} ~/.acme.sh/${ipv6}_ecc 2> /dev/null
        rm -rf ${certDir} 2> /dev/null
        return 1
    fi

    echo -e "${green}Certificate issued successfully, installing...${plain}"

    # Install certificate
    # Note: acme.sh may report "Reload error" and exit non-zero if reloadcmd fails,
    # but the cert files are still installed. We check for files instead of exit code.
    ~/.acme.sh/acme.sh --installcert -d ${ipv4} \
        --key-file "${certDir}/privkey.pem" \
        --fullchain-file "${certDir}/fullchain.pem" \
        --reloadcmd "${reloadCmd}" 2>&1 || true

    # Verify certificate files exist (don't rely on exit code - reloadcmd failure causes non-zero)
    if [[ ! -f "${certDir}/fullchain.pem" || ! -f "${certDir}/privkey.pem" ]]; then
        echo -e "${red}Certificate files not found after installation${plain}"
        # Cleanup acme.sh data for both IPv4 and IPv6 if specified
        rm -rf ~/.acme.sh/${ipv4} ~/.acme.sh/${ipv4}_ecc 2> /dev/null
        [[ -n "$ipv6" ]] && rm -rf ~/.acme.sh/${ipv6} ~/.acme.sh/${ipv6}_ecc 2> /dev/null
        rm -rf ${certDir} 2> /dev/null
        return 1
    fi

    echo -e "${green}Certificate files installed successfully${plain}"

    # Enable auto-upgrade for acme.sh (ensures cron job runs)
    ~/.acme.sh/acme.sh --upgrade --auto-upgrade > /dev/null 2>&1

    # Secure permissions: private key readable only by owner
    chmod 600 ${certDir}/privkey.pem 2> /dev/null
    chmod 644 ${certDir}/fullchain.pem 2> /dev/null

    # Configure panel to use the certificate
    echo -e "${green}Setting certificate paths for the panel...${plain}"
    ${xui_folder}/x-ui cert -webCert "${certDir}/fullchain.pem" -webCertKey "${certDir}/privkey.pem"

    if [ $? -ne 0 ]; then
        echo -e "${yellow}Warning: Could not set certificate paths automatically${plain}"
        echo -e "${yellow}Certificate files are at:${plain}"
        echo -e "  Cert: ${certDir}/fullchain.pem"
        echo -e "  Key:  ${certDir}/privkey.pem"
    else
        echo -e "${green}Certificate paths configured successfully${plain}"
    fi

    echo -e "${green}IP certificate installed and configured successfully!${plain}"
    echo -e "${green}Certificate valid for ~6 days, auto-renews via acme.sh cron job.${plain}"
    echo -e "${yellow}acme.sh will automatically renew and reload x-ui before expiry.${plain}"
    return 0
}

# Comprehensive manual SSL certificate issuance via acme.sh
ssl_cert_issue() {
    local existing_webBasePath=$(${xui_folder}/x-ui setting -show true | grep 'webBasePath:' | awk -F': ' '{print $2}' | tr -d '[:space:]' | sed 's#^/##')
    local existing_port=$(${xui_folder}/x-ui setting -show true | grep 'port:' | awk -F': ' '{print $2}' | tr -d '[:space:]')

    # check for acme.sh first
    if ! command -v ~/.acme.sh/acme.sh &> /dev/null; then
        echo "acme.sh could not be found. Installing now..."
        cd ~ || return 1
        install_pinned_acme
        if [ $? -ne 0 ]; then
            echo -e "${red}Failed to install acme.sh${plain}"
            return 1
        else
            echo -e "${green}acme.sh installed successfully${plain}"
        fi
    fi

    # get the domain here, and we need to verify it
    local domain=""
    while true; do
        read -rp "Please enter your domain name: " domain
        domain="${domain// /}" # Trim whitespace

        if [[ -z "$domain" ]]; then
            echo -e "${red}Domain name cannot be empty. Please try again.${plain}"
            continue
        fi

        if ! is_domain "$domain"; then
            echo -e "${red}Invalid domain format: ${domain}. Please enter a valid domain name.${plain}"
            continue
        fi

        break
    done
    echo -e "${green}Your domain is: ${domain}, checking it...${plain}"
    SSL_ISSUED_DOMAIN="${domain}"

    # detect existing certificate and reuse it only if its files are actually
    # present and non-empty. acme.sh stores ECC certs under ${domain}_ecc and RSA
    # certs under ${domain}; a failed issuance can leave a domain entry in --list
    # with no usable cert files, which must not be reused (it produces a 0-byte
    # fullchain.pem). Broken partial state is cleaned up so issuance can proceed.
    local cert_exists=0
    if ~/.acme.sh/acme.sh --list 2> /dev/null | awk '{print $1}' | grep -Fxq "${domain}"; then
        local acmeCertDir=""
        if [[ -s ~/.acme.sh/${domain}_ecc/fullchain.cer && -s ~/.acme.sh/${domain}_ecc/${domain}.key ]]; then
            acmeCertDir=~/.acme.sh/${domain}_ecc
        elif [[ -s ~/.acme.sh/${domain}/fullchain.cer && -s ~/.acme.sh/${domain}/${domain}.key ]]; then
            acmeCertDir=~/.acme.sh/${domain}
        fi
        if [[ -n "${acmeCertDir}" ]]; then
            cert_exists=1
            local certInfo=$(~/.acme.sh/acme.sh --list 2> /dev/null | grep -F "${domain}")
            echo -e "${yellow}Existing certificate found for ${domain}, will reuse it.${plain}"
            [[ -n "${certInfo}" ]] && echo "$certInfo"
        else
            echo -e "${yellow}Found incomplete acme.sh state for ${domain} (no valid certificate files); cleaning it up and re-issuing.${plain}"
            rm -rf ~/.acme.sh/${domain} ~/.acme.sh/${domain}_ecc
        fi
    fi
    if [[ ${cert_exists} -eq 0 ]]; then
        echo -e "${green}Your domain is ready for issuing certificates now...${plain}"
    fi

    # create a directory for the certificate
    certPath="/root/cert/${domain}"
    if [ ! -d "$certPath" ]; then
        mkdir -p "$certPath"
    else
        rm -rf "$certPath"
        mkdir -p "$certPath"
    fi

    # get the port number for the standalone server
    local WebPort=80
    read -rp "Please choose which port to use (default is 80): " WebPort
    if [[ ${WebPort} -gt 65535 || ${WebPort} -lt 1 ]]; then
        echo -e "${yellow}Your input ${WebPort} is invalid, will use default port 80.${plain}"
        WebPort=80
    fi
    echo -e "${green}Will use port: ${WebPort} to issue certificates. Please make sure this port is open.${plain}"

    # Stop panel temporarily
    echo -e "${yellow}Stopping panel temporarily...${plain}"
    systemctl stop x-ui 2> /dev/null || rc-service x-ui stop 2> /dev/null

    if [[ ${cert_exists} -eq 0 ]]; then
        # issue the certificate
        ~/.acme.sh/acme.sh --set-default-ca --server letsencrypt --force
        ~/.acme.sh/acme.sh --issue -d ${domain} $(acme_listen_flag) --standalone --httpport ${WebPort} --force
        if [ $? -ne 0 ]; then
            echo -e "${red}Issuing certificate failed, please check logs.${plain}"
            rm -rf ~/.acme.sh/${domain} ~/.acme.sh/${domain}_ecc
            systemctl start x-ui 2> /dev/null || rc-service x-ui start 2> /dev/null
            return 1
        else
            echo -e "${green}Issuing certificate succeeded, installing certificates...${plain}"
        fi
    else
        echo -e "${green}Using existing certificate, installing certificates...${plain}"
    fi

    # Setup reload command
    reloadCmd="systemctl restart x-ui || rc-service x-ui restart"
    echo -e "${green}Default --reloadcmd for ACME is: ${yellow}systemctl restart x-ui || rc-service x-ui restart${plain}"
    echo -e "${green}This command will run on every certificate issue and renew.${plain}"
    read -rp "Would you like to modify --reloadcmd for ACME? (y/n): " setReloadcmd
    if [[ "$setReloadcmd" == "y" || "$setReloadcmd" == "Y" ]]; then
        echo -e "\n${green}\t1.${plain} Preset: systemctl reload nginx ; systemctl restart x-ui"
        echo -e "${green}\t2.${plain} Input your own command"
        echo -e "${green}\t0.${plain} Keep default reloadcmd"
        read -rp "Choose an option: " choice
        case "$choice" in
            1)
                echo -e "${green}Reloadcmd is: systemctl reload nginx ; systemctl restart x-ui${plain}"
                reloadCmd="systemctl reload nginx ; systemctl restart x-ui"
                ;;
            2)
                echo -e "${yellow}It's recommended to put x-ui restart at the end${plain}"
                read -rp "Please enter your custom reloadcmd: " reloadCmd
                echo -e "${green}Reloadcmd is: ${reloadCmd}${plain}"
                ;;
            *)
                echo -e "${green}Keeping default reloadcmd${plain}"
                ;;
        esac
    fi

    # install the certificate
    local installOutput=""
    installOutput=$(~/.acme.sh/acme.sh --installcert -d ${domain} \
        --key-file /root/cert/${domain}/privkey.pem \
        --fullchain-file /root/cert/${domain}/fullchain.pem --reloadcmd "${reloadCmd}" 2>&1)
    local installRc=$?
    echo "${installOutput}"

    local installWroteFiles=0
    if echo "${installOutput}" | grep -q "Installing key to:" && echo "${installOutput}" | grep -q "Installing full chain to:"; then
        installWroteFiles=1
    fi

    if [[ -f "/root/cert/${domain}/privkey.pem" && -f "/root/cert/${domain}/fullchain.pem" && (${installRc} -eq 0 || ${installWroteFiles} -eq 1) ]]; then
        echo -e "${green}Installing certificate succeeded, enabling auto renew...${plain}"
    else
        echo -e "${red}Installing certificate failed, exiting.${plain}"
        if [[ ${cert_exists} -eq 0 ]]; then
            rm -rf ~/.acme.sh/${domain} ~/.acme.sh/${domain}_ecc
        fi
        systemctl start x-ui 2> /dev/null || rc-service x-ui start 2> /dev/null
        return 1
    fi

    # enable auto-renew
    ~/.acme.sh/acme.sh --upgrade --auto-upgrade
    if [ $? -ne 0 ]; then
        echo -e "${yellow}Auto renew setup had issues, certificate details:${plain}"
        ls -lah /root/cert/${domain}/
        # Secure permissions: private key readable only by owner
        chmod 600 $certPath/privkey.pem 2> /dev/null
        chmod 644 $certPath/fullchain.pem 2> /dev/null
    else
        echo -e "${green}Auto renew succeeded, certificate details:${plain}"
        ls -lah /root/cert/${domain}/
        # Secure permissions: private key readable only by owner
        chmod 600 $certPath/privkey.pem 2> /dev/null
        chmod 644 $certPath/fullchain.pem 2> /dev/null
    fi

    # start panel
    systemctl start x-ui 2> /dev/null || rc-service x-ui start 2> /dev/null

    # Prompt user to set panel paths after successful certificate installation
    read -rp "Would you like to set this certificate for the panel? (y/n): " setPanel
    if [[ "$setPanel" == "y" || "$setPanel" == "Y" ]]; then
        local webCertFile="/root/cert/${domain}/fullchain.pem"
        local webKeyFile="/root/cert/${domain}/privkey.pem"

        if [[ -f "$webCertFile" && -f "$webKeyFile" ]]; then
            ${xui_folder}/x-ui cert -webCert "$webCertFile" -webCertKey "$webKeyFile"
            echo -e "${green}Certificate paths set for the panel${plain}"
            echo -e "${green}Certificate File: $webCertFile${plain}"
            echo -e "${green}Private Key File: $webKeyFile${plain}"
            echo ""
            echo -e "${green}Access URL: https://${domain}:${existing_port}/${existing_webBasePath}${plain}"
            echo -e "${yellow}Panel will restart to apply SSL certificate...${plain}"
            systemctl restart x-ui 2> /dev/null || rc-service x-ui restart 2> /dev/null
        else
            echo -e "${red}Error: Certificate or private key file not found for domain: $domain.${plain}"
        fi
    else
        echo -e "${yellow}Skipping panel path setting.${plain}"
    fi

    return 0
}

# Reusable interactive SSL setup (domain or IP)
# Sets global `SSL_HOST` to the chosen domain/IP for Access URL usage
prompt_and_setup_ssl() {
    local panel_port="$1"
    local web_base_path="$2"
    local server_ip="$3"

    local ssl_choice=""
    SSL_SCHEME="https"

    echo -e "${yellow}Choose SSL certificate setup method:${plain}"
    echo -e "${green}1.${plain} Let's Encrypt for Domain (90-day validity, auto-renews)"
    echo -e "${green}2.${plain} Let's Encrypt for IP Address (6-day validity, auto-renews)"
    echo -e "${green}3.${plain} Custom SSL Certificate (Path to existing files)"
    echo -e "${green}4.${plain} Skip SSL (advanced — behind reverse proxy / SSH tunnel only)"
    echo -e "${blue}Note:${plain} Options 1 & 2 require port 80 open. Option 3 requires manual paths."
    echo -e "${blue}Note:${plain} Option 4 serves the panel over plain HTTP — only safe behind nginx/Caddy or an SSH tunnel."
    read -rp "Choose an option (default 2 for IP): " ssl_choice
    ssl_choice="${ssl_choice// /}" # Trim whitespace

    # Default to 2 (IP cert) if input is empty or invalid (not 1, 3 or 4)
    if [[ "$ssl_choice" != "1" && "$ssl_choice" != "3" && "$ssl_choice" != "4" ]]; then
        ssl_choice="2"
    fi

    case "$ssl_choice" in
        1)
            # User chose Let's Encrypt domain option
            echo -e "${green}Using Let's Encrypt for domain certificate...${plain}"
            if ssl_cert_issue; then
                local cert_domain="${SSL_ISSUED_DOMAIN}"
                if [[ -z "${cert_domain}" ]]; then
                    cert_domain=$(~/.acme.sh/acme.sh --list 2> /dev/null | tail -1 | awk '{print $1}')
                fi

                if [[ -n "${cert_domain}" ]]; then
                    SSL_HOST="${cert_domain}"
                    echo -e "${green}✓ SSL certificate configured successfully with domain: ${cert_domain}${plain}"
                else
                    echo -e "${yellow}SSL setup may have completed, but domain extraction failed${plain}"
                    SSL_HOST="${server_ip}"
                fi
            else
                echo -e "${red}SSL certificate setup failed for domain mode.${plain}"
                SSL_HOST="${server_ip}"
            fi
            ;;
        2)
            # User chose Let's Encrypt IP certificate option
            echo -e "${green}Using Let's Encrypt for IP certificate (shortlived profile)...${plain}"

            # Ask for optional IPv6
            local ipv6_addr=""
            read -rp "Do you have an IPv6 address to include? (leave empty to skip): " ipv6_addr
            ipv6_addr="${ipv6_addr// /}" # Trim whitespace

            # Stop panel if running (port 80 needed)
            if [[ $release == "alpine" ]]; then
                rc-service x-ui stop > /dev/null 2>&1
            else
                systemctl stop x-ui > /dev/null 2>&1
            fi

            setup_ip_certificate "${server_ip}" "${ipv6_addr}"
            if [ $? -eq 0 ]; then
                SSL_HOST="${server_ip}"
                echo -e "${green}✓ Let's Encrypt IP certificate configured successfully${plain}"
            else
                echo -e "${red}✗ IP certificate setup failed. Please check port 80 is open.${plain}"
                SSL_HOST="${server_ip}"
            fi
            ;;
        3)
            # User chose Custom Paths (User Provided) option
            echo -e "${green}Using custom existing certificate...${plain}"
            local custom_cert=""
            local custom_key=""
            local custom_domain=""

            # 3.1 Request Domain to compose Panel URL later
            read -rp "Please enter domain name certificate issued for: " custom_domain
            custom_domain="${custom_domain// /}" # Remove spaces

            # 3.2 Loop for Certificate Path
            while true; do
                read -rp "Input certificate path (keywords: .crt / fullchain): " custom_cert
                # Strip quotes if present
                custom_cert=$(echo "$custom_cert" | tr -d '"' | tr -d "'")

                if [[ -f "$custom_cert" && -r "$custom_cert" && -s "$custom_cert" ]]; then
                    break
                elif [[ ! -f "$custom_cert" ]]; then
                    echo -e "${red}Error: File does not exist! Try again.${plain}"
                elif [[ ! -r "$custom_cert" ]]; then
                    echo -e "${red}Error: File exists but is not readable (check permissions)!${plain}"
                else
                    echo -e "${red}Error: File is empty!${plain}"
                fi
            done

            # 3.3 Loop for Private Key Path
            while true; do
                read -rp "Input private key path (keywords: .key / privatekey): " custom_key
                # Strip quotes if present
                custom_key=$(echo "$custom_key" | tr -d '"' | tr -d "'")

                if [[ -f "$custom_key" && -r "$custom_key" && -s "$custom_key" ]]; then
                    break
                elif [[ ! -f "$custom_key" ]]; then
                    echo -e "${red}Error: File does not exist! Try again.${plain}"
                elif [[ ! -r "$custom_key" ]]; then
                    echo -e "${red}Error: File exists but is not readable (check permissions)!${plain}"
                else
                    echo -e "${red}Error: File is empty!${plain}"
                fi
            done

            # 3.4 Apply Settings via x-ui binary
            ${xui_folder}/x-ui cert -webCert "$custom_cert" -webCertKey "$custom_key" > /dev/null 2>&1

            # Set SSL_HOST for composing Panel URL
            if [[ -n "$custom_domain" ]]; then
                SSL_HOST="$custom_domain"
            else
                SSL_HOST="${server_ip}"
            fi

            echo -e "${green}✓ Custom certificate paths applied.${plain}"
            echo -e "${yellow}Note: You are responsible for renewing these files externally.${plain}"

            systemctl restart x-ui > /dev/null 2>&1 || rc-service x-ui restart > /dev/null 2>&1
            ;;
        4)
            echo ""
            echo -e "${red}⚠ Panel will be installed WITHOUT SSL/TLS.${plain}"
            echo -e "${yellow}Login credentials and cookies will travel as plain HTTP.${plain}"
            echo -e "${yellow}Only safe when:${plain}"
            echo -e "${yellow}  • A reverse proxy (nginx, Caddy, Traefik) terminates TLS for you, or${plain}"
            echo -e "${yellow}  • You access the panel exclusively via SSH tunnel${plain}"
            echo ""

            SSL_SCHEME="http"
            SSL_HOST="${server_ip}"

            local bind_local=""
            read -rp "Bind the panel to 127.0.0.1 only? (recommended — forces SSH tunnel / reverse-proxy access) [y/N]: " bind_local
            if [[ "$bind_local" == "y" || "$bind_local" == "Y" ]]; then
                ${xui_folder}/x-ui setting -listenIP "127.0.0.1" > /dev/null 2>&1
                SSL_HOST="127.0.0.1"
                echo -e "${green}✓ Panel bound to 127.0.0.1 only. It is now unreachable from the public internet.${plain}"
                echo ""
                echo -e "${green}SSH Port Forwarding — open the panel from your local machine via:${plain}"
                echo -e "  Standard SSH command:"
                echo -e "  ${yellow}ssh -L 2222:127.0.0.1:${panel_port} root@${server_ip}${plain}"
                echo -e "  If using an SSH key:"
                echo -e "  ${yellow}ssh -i <sshkeypath> -L 2222:127.0.0.1:${panel_port} root@${server_ip}${plain}"
                echo -e "  Then open in your browser:"
                echo -e "  ${yellow}http://localhost:2222/${web_base_path}${plain}"
                echo ""
                echo -e "${yellow}Alternative: point a reverse proxy (nginx/Caddy) at 127.0.0.1:${panel_port} and let it terminate TLS.${plain}"
            else
                echo -e "${yellow}Panel will listen on all interfaces over plain HTTP. Make sure something else is terminating TLS in front of it.${plain}"
            fi

            systemctl restart x-ui > /dev/null 2>&1 || rc-service x-ui restart > /dev/null 2>&1
            echo -e "${green}✓ SSL setup skipped.${plain}"
            ;;
        *)
            echo -e "${red}Invalid option. Skipping SSL setup.${plain}"
            SSL_HOST="${server_ip}"
            ;;
    esac
}

config_after_install() {
    local existing_hasDefaultCredential=$(${xui_folder}/x-ui setting -show true | grep -Eo 'hasDefaultCredential: .+' | awk '{print $2}')
    local existing_hasUser=$(${xui_folder}/x-ui setting -show true | grep -Eo 'hasUser: .+' | awk '{print $2}')
    # A new panel has no account at this point. Provision its random first
    # administrator here, before the service starts, so the normal login page
    # is ready immediately and no browser-side setup step is required.
    local existing_webBasePath=$(${xui_folder}/x-ui setting -show true | grep -Eo 'webBasePath: .+' | awk '{print $2}' | sed 's#^/##')
    local existing_port=$(${xui_folder}/x-ui setting -show true | grep -Eo 'port: .+' | awk '{print $2}')
    # Properly detect empty cert by checking if cert: line exists and has content after it
    local existing_cert=$(${xui_folder}/x-ui setting -getCert true | grep 'cert:' | awk -F': ' '{print $2}' | tr -d '[:space:]')
    local URL_lists=(
        "https://api4.ipify.org"
        "https://ipv4.icanhazip.com"
        "https://v4.api.ipinfo.io/ip"
        "https://ipv4.myexternalip.com/raw"
        "https://4.ident.me"
        "https://check-host.net/ip"
    )
    local server_ip=""
    for ip_address in "${URL_lists[@]}"; do
        local response=$(curl -s -w "\n%{http_code}" --max-time 3 "${ip_address}" 2> /dev/null)
        local http_code=$(echo "$response" | tail -n1)
        local ip_result=$(echo "$response" | head -n-1 | tr -d '[:space:]"')
        if [[ "${http_code}" == "200" && "${ip_result}" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            server_ip="${ip_result}"
            break
        fi
    done

    if [[ -z "$server_ip" ]]; then
        echo -e "${yellow}Could not auto-detect server IP from any provider.${plain}"
        while [[ -z "$server_ip" ]]; do
            read -rp "Please enter your server's public IPv4 address: " server_ip
            server_ip="${server_ip// /}"
            if [[ ! "$server_ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
                echo -e "${red}Invalid IPv4 address. Please try again.${plain}"
                server_ip=""
            fi
        done
    fi

    if [[ ${#existing_webBasePath} -lt 4 || "$existing_hasUser" != "true" ]]; then
        if [[ "$existing_hasDefaultCredential" == "true" || "$existing_hasUser" != "true" ]]; then
            local config_webBasePath
            if [[ ${#existing_webBasePath} -lt 4 ]]; then
                config_webBasePath=$(gen_random_string 18)
            else
                config_webBasePath="$existing_webBasePath"
            fi
            local config_username=$(gen_random_string 24)
            local config_password=$(gen_random_string 24)

            local db_label="SQLite (/etc/x-ui/x-ui.db)"
            echo ""
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${green}     Database Selection                    ${plain}"
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "  1) SQLite     (default — recommended for < 500 clients)"
            echo -e "  2) PostgreSQL (recommended for high client counts / many nodes)"
            read -rp "Choose [1]: " db_choice
            db_choice="${db_choice:-1}"
            if [[ "$db_choice" == "2" ]]; then
                local xui_env_file
                case "${release}" in
                    ubuntu | debian | armbian)
                        xui_env_file="/etc/default/x-ui"
                        ;;
                    arch | manjaro | parch | alpine)
                        xui_env_file="/etc/conf.d/x-ui"
                        ;;
                    *)
                        xui_env_file="/etc/sysconfig/x-ui"
                        ;;
                esac

                local xui_dsn=""
                local pg_mode=""
                local pg_local_installed=0
                while [[ -z "$xui_dsn" ]]; do
                    echo ""
                    echo -e "  1) Install PostgreSQL locally and create a dedicated user/db (recommended)"
                    echo -e "  2) Use an existing PostgreSQL server (enter DSN)"
                    read -rp "Choose [1]: " pg_mode
                    pg_mode="${pg_mode:-1}"
                    if [[ "$pg_mode" == "2" ]]; then
                        while [[ -z "$xui_dsn" ]]; do
                            read -rp "Enter PostgreSQL DSN (postgres://user:pass@host:port/dbname?sslmode=disable): " xui_dsn
                            xui_dsn="${xui_dsn// /}"
                        done
                        db_label="PostgreSQL (external)"
                    else
                        echo -e "${yellow}Installing PostgreSQL — this may take a moment...${plain}"
                        local pg_cred_file
                        pg_cred_file=$(mktemp 2> /dev/null) || pg_cred_file=$(mktemp -t x-ui-pg-creds.XXXXXXXX)
                        if [[ -z "${pg_cred_file}" ]]; then
                            echo -e "${red}Failed to create temporary credentials file.${plain}"
                            xui_dsn=""
                            continue
                        fi
                        if xui_dsn=$(PG_CRED_FILE="${pg_cred_file}" install_postgres_local); then
                            pg_local_installed=1
                            if [[ -r "${pg_cred_file}" ]]; then
                                # shellcheck disable=SC1090
                                source "${pg_cred_file}"
                            fi
                            rm -f "${pg_cred_file}"
                            db_label="PostgreSQL (${PG_USER}@${PG_HOST}:${PG_PORT}/${PG_DB})"
                        else
                            rm -f "${pg_cred_file}"
                            echo ""
                            echo -e "${red}PostgreSQL installation failed.${plain}"
                            echo -e "  1) Retry local install"
                            echo -e "  2) Enter an external DSN instead"
                            echo -e "  3) Abort install"
                            echo -e "  4) Fall back to SQLite"
                            read -rp "Choose [1]: " pg_fail
                            pg_fail="${pg_fail:-1}"
                            case "$pg_fail" in
                                2) pg_mode="2" ;;
                                3)
                                    echo -e "${red}Install aborted.${plain}"
                                    exit 1
                                    ;;
                                4)
                                    db_choice="1"
                                    xui_dsn=""
                                    break
                                    ;;
                                *) xui_dsn="" ;;
                            esac
                        fi
                    fi
                done
                if [[ -n "$xui_dsn" ]]; then
                    install -d -m 755 "$(dirname "$xui_env_file")"
                    umask 077
                    cat > "$xui_env_file" << EOF
XUI_DB_TYPE=postgres
XUI_DB_DSN=${xui_dsn}
EOF
                    chmod 600 "$xui_env_file"
                    umask 022
                    export XUI_DB_TYPE=postgres
                    export XUI_DB_DSN="${xui_dsn}"
                    ensure_pg_client || echo -e "${yellow}⚠ Could not install pg_dump/pg_restore. In-panel database backup/restore will be unavailable until you install the postgresql-client package.${plain}"
                fi
            fi

            read -rp "Would you like to customize the Panel Port settings? (If not, a random port will be applied) [y/n]: " config_confirm
            if [[ "${config_confirm}" == "y" || "${config_confirm}" == "Y" ]]; then
                read -rp "Please set up the panel port: " config_port
                echo -e "${yellow}Your Panel Port is: ${config_port}${plain}"
            else
                local config_port=$(shuf -i 1024-62000 -n 1)
                echo -e "${yellow}Generated random port: ${config_port}${plain}"
            fi

            # Provision the first administrator before x-ui.service is started.
            # The generated secret is shown only in this installer session; the
            # panel stores only its bcrypt hash. Verify the result because the
            # legacy settings command reports some database errors on stdout.
            if ! ${xui_folder}/x-ui setting -username "${config_username}" -password "${config_password}" -port "${config_port}" -webBasePath "${config_webBasePath}"; then
                echo -e "${red}Failed to provision the initial panel administrator.${plain}"
                return 1
            fi
            local provisioned_hasUser=$(${xui_folder}/x-ui setting -show true | grep -Eo 'hasUser: .+' | awk '{print $2}')
            if [[ "$provisioned_hasUser" != "true" ]]; then
                echo -e "${red}Initial administrator provisioning did not complete; x-ui.service was not started.${plain}"
                return 1
            fi

            echo ""
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${green}     SSL Certificate Setup (RECOMMENDED)   ${plain}"
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${yellow}SSL is strongly recommended. Skip only if a reverse proxy${plain}"
            echo -e "${yellow}or SSH tunnel handles TLS for you.${plain}"
            echo -e "${yellow}Let's Encrypt now supports both domains and IP addresses!${plain}"
            echo ""

            prompt_and_setup_ssl "${config_port}" "${config_webBasePath}" "${server_ip}"

            # Retrieve the API token for display
            local config_apiToken=$(${xui_folder}/x-ui setting -getApiToken true | grep -Eo 'apiToken: .+' | awk '{print $2}')

            # Display final credentials and access information
            echo ""
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${green}     Panel Installation Complete!         ${plain}"
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${green}Username:    ${config_username}${plain}"
            echo -e "${green}Password:    ${config_password}${plain}"
            echo -e "${green}Port:        ${config_port}${plain}"
            echo -e "${green}WebBasePath: ${config_webBasePath}${plain}"
            echo -e "${green}Database:    ${db_label}${plain}"
            echo -e "${green}Access URL:  ${SSL_SCHEME}://${SSL_HOST}:${config_port}/${config_webBasePath}${plain}"
            echo -e "${green}API Token:   ${config_apiToken}${plain}"
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${yellow}⚠ IMPORTANT: Save these credentials securely!${plain}"
            if [[ "$SSL_SCHEME" == "https" ]]; then
                echo -e "${yellow}⚠ SSL Certificate: Enabled and configured${plain}"
            else
                echo -e "${yellow}⚠ SSL Certificate: Skipped — panel is HTTP-only. Use a reverse proxy or SSH tunnel.${plain}"
            fi

            if [[ "$db_choice" == "2" ]]; then
                echo ""
                echo -e "${green}PostgreSQL backup & restore is built into the panel:${plain}"
                echo -e "  ${blue}${SSL_SCHEME}://${SSL_HOST}:${config_port}/${config_webBasePath}${plain} → Backup & Restore"
                echo -e "${yellow}  Back Up downloads a pg_dump .dump file; Restore reloads it via pg_restore.${plain}"
            fi

            if [[ "$db_choice" == "2" && "$pg_local_installed" == "1" ]]; then
                echo ""
                echo -e "${green}═══════════════════════════════════════════${plain}"
                echo -e "${green}     PostgreSQL Credentials               ${plain}"
                echo -e "${green}═══════════════════════════════════════════${plain}"
                echo -e "${green}DB Name:    ${PG_DB}${plain}"
                echo -e "${green}Username:   ${PG_USER}${plain}"
                echo -e "${green}Password:   ${PG_PASS}${plain}"
                echo -e "${green}Host:       ${PG_HOST}${plain}"
                echo -e "${green}Port:       ${PG_PORT}${plain}"
                echo -e "${green}DSN:        ${xui_dsn}${plain}"
                echo -e "${green}Env file:   ${xui_env_file}${plain}"
                echo -e "${green}-------------------------------------------${plain}"
                echo -e "${green}Connect from this server:${plain}"
                echo -e "  ${blue}sudo -u postgres psql -d ${PG_DB}${plain}      (as the postgres superuser)"
                echo -e "  ${blue}PGPASSWORD='${PG_PASS}' psql -h ${PG_HOST} -p ${PG_PORT} -U ${PG_USER} -d ${PG_DB}${plain}"
                echo -e "${green}═══════════════════════════════════════════${plain}"
                echo -e "${yellow}⚠ The panel reads these credentials from ${xui_env_file}.${plain}"
                echo -e "${yellow}⚠ Save the password — it is not stored anywhere else in plain text.${plain}"
                unset PG_USER PG_PASS PG_HOST PG_PORT PG_DB
            fi
        else
            local config_webBasePath=$(gen_random_string 18)
            echo -e "${yellow}WebBasePath is missing or too short. Generating a new one...${plain}"
            ${xui_folder}/x-ui setting -webBasePath "${config_webBasePath}"
            echo -e "${green}New WebBasePath: ${config_webBasePath}${plain}"

            # If the panel is already installed but no certificate is configured, prompt for SSL now
            if [[ -z "${existing_cert}" ]]; then
                echo ""
                echo -e "${green}═══════════════════════════════════════════${plain}"
                echo -e "${green}     SSL Certificate Setup (RECOMMENDED)   ${plain}"
                echo -e "${green}═══════════════════════════════════════════${plain}"
                echo -e "${yellow}Let's Encrypt now supports both domains and IP addresses!${plain}"
                echo ""
                prompt_and_setup_ssl "${existing_port}" "${config_webBasePath}" "${server_ip}"
                echo -e "${green}Access URL:  ${SSL_SCHEME}://${SSL_HOST}:${existing_port}/${config_webBasePath}${plain}"
            else
                # If a cert already exists, just show the access URL
                echo -e "${green}Access URL: https://${server_ip}:${existing_port}/${config_webBasePath}${plain}"
            fi
        fi
    else
        if [[ "$existing_hasDefaultCredential" == "true" ]]; then
            local config_username=$(gen_random_string 24)
            local config_password=$(gen_random_string 24)

            echo -e "${yellow}Default credentials detected. Security update required...${plain}"
            ${xui_folder}/x-ui setting -username "${config_username}" -password "${config_password}"
            echo -e "Generated new random login credentials:"
            echo -e "###############################################"
            echo -e "${green}Username: ${config_username}${plain}"
            echo -e "${green}Password: ${config_password}${plain}"
            echo -e "###############################################"
        else
            echo -e "${green}Username, Password, and WebBasePath are properly set.${plain}"
        fi

        # Existing install: if no cert configured, prompt user for SSL setup
        # Properly detect empty cert by checking if cert: line exists and has content after it
        existing_cert=$(${xui_folder}/x-ui setting -getCert true | grep 'cert:' | awk -F': ' '{print $2}' | tr -d '[:space:]')
        if [[ -z "$existing_cert" ]]; then
            echo ""
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${green}     SSL Certificate Setup (RECOMMENDED)   ${plain}"
            echo -e "${green}═══════════════════════════════════════════${plain}"
            echo -e "${yellow}Let's Encrypt now supports both domains and IP addresses!${plain}"
            echo ""
            prompt_and_setup_ssl "${existing_port}" "${existing_webBasePath}" "${server_ip}"
            echo -e "${green}Access URL:  ${SSL_SCHEME}://${SSL_HOST}:${existing_port}/${existing_webBasePath}${plain}"
        else
            echo -e "${green}SSL certificate already configured. No action needed.${plain}"
        fi
    fi

    if ! ${xui_folder}/x-ui migrate; then
        echo -e "${red}Database migration failed; x-ui will not be started with a partially migrated database.${plain}"
        return 1
    fi
}

# Panel-side assets (x-ui.sh, systemd units, x-ui.rc) are fetched from the
# exact PHOENIX release tag selected by the dynamic launcher. Never fall back to
# a branch or an older tag: mixing files from different releases can pair an
# incompatible management script with the panel binary.
# Optional HTTPS mirror or reverse-proxy prefix for restricted networks (e.g. Iran).
# Leave empty to download directly from GitHub. SHA-256 verification is always enforced.
PHOENIX_GITHUB_MIRROR="${PHOENIX_GITHUB_MIRROR:-}"
PHOENIX_PROXY_URL="${PHOENIX_PROXY_URL:-}"

phoenix_candidate_urls() {
    local url="$1"
    printf '%s\n' "$url"
    if [[ -n "$PHOENIX_GITHUB_MIRROR" && "$PHOENIX_GITHUB_MIRROR" == https://* ]]; then
        printf '%s/%s\n' "${PHOENIX_GITHUB_MIRROR%/}" "$url"
    fi
    if [[ -n "$PHOENIX_PROXY_URL" && "$PHOENIX_PROXY_URL" == https://* && "$PHOENIX_PROXY_URL" != "$PHOENIX_GITHUB_MIRROR" ]]; then
        printf '%s/%s\n' "${PHOENIX_PROXY_URL%/}" "$url"
    fi
}

phoenix_fetch_file() {
    local out="$1" url="$2" candidate attempt=0
    local -a curl_opts=(-fLRsS --connect-timeout 10 --speed-limit 1024 --speed-time 30 --retry 2 --retry-delay 2 --proto '=https' --proto-redir '=https' --tlsv1.2)
    while IFS= read -r candidate; do
        [[ -n "$candidate" ]] || continue
        attempt=$((attempt + 1))
        if [[ "$attempt" -gt 1 ]]; then
            echo -e "${yellow}Trying fallback source (${attempt}): ${candidate}${plain}"
        fi
        if curl "${curl_opts[@]}" -o "$out" "$candidate"; then
            return 0
        fi
        echo -e "${yellow}Retrying over IPv4 (-4): ${candidate}${plain}"
        if curl -4 "${curl_opts[@]}" -o "$out" "$candidate"; then
            return 0
        fi
        rm -f "$out"
    done < <(phoenix_candidate_urls "$url")
    echo -e "${red}All download sources failed for ${url}.${plain}"
    echo -e "${yellow}Hint: On restricted networks, set PHOENIX_GITHUB_MIRROR or PHOENIX_PROXY_URL to an HTTPS mirror/proxy and retry.${plain}"
    return 1
}

phoenix_tag_from_redirect() {
    local url="$1" location
    location="$(curl -4fsSIL --connect-timeout 10 --max-redirs 0 -o /dev/null -w '%{redirect_url}' "$url" 2> /dev/null || true)"
    if [[ "$location" =~ /releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9._-]*)?) ]]; then
        printf '%s' "${BASH_REMATCH[1]}"
    fi
}

phoenix_latest_tag() {
    local tag="" api_url="https://api.github.com/repos/${PHOENIX_REPO}/releases/latest"
    local web_url="https://github.com/${PHOENIX_REPO}/releases/latest" candidate
    while IFS= read -r candidate; do
        [[ -n "$candidate" ]] || continue
        tag="$(curl -4fsSL --connect-timeout 10 --retry 2 --retry-delay 2 "$candidate" 2> /dev/null \
            | grep -m1 '"tag_name":' \
            | sed -E 's/.*"([^"]+)".*/\1/')"
        if [[ -n "$tag" ]]; then
            printf '%s' "$tag"
            return 0
        fi
    done < <(phoenix_candidate_urls "$api_url")
    # Fallback when api.github.com is rate-limited or blocked: parse redirect header.
    while IFS= read -r candidate; do
        [[ -n "$candidate" ]] || continue
        tag="$(phoenix_tag_from_redirect "$candidate")"
        if [[ -n "$tag" ]]; then
            printf '%s' "$tag"
            return 0
        fi
    done < <(phoenix_candidate_urls "$web_url")
    return 1
}
phoenix_ref="${PHOENIX_REF:-${1:-${tag_version:-}}}"
if [[ -z "${phoenix_ref}" ]]; then
    phoenix_ref="$(phoenix_latest_tag)"
fi
if [[ -z "${phoenix_ref}" ]]; then
    echo -e "${red}Could not resolve the latest PHOENIX release tag; installation aborted.${plain}"
    exit 1
fi
if ! [[ "${phoenix_ref}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9._-]*)?$ ]]; then
    echo -e "${red}Resolved PHOENIX release tag is invalid; installation aborted.${plain}"
    exit 1
fi
phoenix_raw_fetch() {
    local out="$1" path="$2"
    if ! phoenix_fetch_file "$out" "https://raw.githubusercontent.com/${PHOENIX_REPO}/${phoenix_ref}/${path}"; then
        echo -e "${red}Release '${phoenix_ref}' asset ${path} could not be fetched; installation aborted.${plain}"
        rm -f "$out"
        return 1
    fi
}

valid_phoenix_release_tag() {
    [[ "$1" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9][A-Za-z0-9._-]*)?$ ]]
}

verify_sha256_file() {
    local expected="$1" file="$2"
    [[ "$expected" =~ ^[[:xdigit:]]{64}$ ]] || return 1
    printf '%s  %s\n' "$expected" "$file" | sha256sum -c --status -
}

release_archive_sha256() {
    local checksum_file="$1" archive_name="$2" hashes
    hashes="$(awk -v name="$archive_name" '
        $2 == name && length($1) == 64 && $1 ~ /^[[:xdigit:]]+$/ {
            print tolower($1)
        }
    ' "$checksum_file")"
    [[ "$(printf '%s\n' "$hashes" | sed '/^$/d' | wc -l)" -eq 1 ]] || return 1
    printf '%s' "${hashes//$'\n'/}"
}

verify_panel_release_archive() {
    local archive_path="$1" tag="$2" archive_name checksum_path expected_hash
    archive_name="$(basename "$archive_path")"
    checksum_path="${archive_path}.sha256"
    if ! phoenix_fetch_file "$checksum_path" "https://github.com/${PHOENIX_REPO}/releases/download/${tag}/${archive_name}.sha256"; then
        rm -f "$checksum_path"
        return 1
    fi
    expected_hash="$(release_archive_sha256 "$checksum_path" "$archive_name")" || {
        rm -f "$checksum_path"
        return 1
    }
    rm -f "$checksum_path"
    verify_sha256_file "$expected_hash" "$archive_path"
}

extract_xray_sha256() {
    local digest_file="$1"
    awk -F '= ' '
        tolower($1) == "sha2-256" || tolower($1) == "sha256" {
            if (length($2) == 64 && $2 ~ /^[[:xdigit:]]+$/) {
                print tolower($2)
            }
        }
    ' "$digest_file"
}

# The panel archive may contain an older bundled core. Resolve and stage the
# current Xray release before stopping or replacing an existing installation,
# then install it over the archive copy after extraction.
XRAY_VERSION=""
xray_install_archive=""
xray_install_digest=""

resolve_latest_xray_version() {
    local releases version
    releases="$(curl -4fsSL --retry 3 --connect-timeout 10 "https://api.github.com/repos/XTLS/Xray-core/releases?per_page=20")" || return 1
    version="$(printf '%s\n' "$releases" \
        | grep -oE '"tag_name"[[:space:]]*:[[:space:]]*"v[0-9]+\.[0-9]+\.[0-9]+"' \
        | sed -E 's/.*"(v[0-9]+\.[0-9]+\.[0-9]+)"/\1/' \
        | sort -V \
        | tail -n 1)"
    [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
    printf '%s\n' "$version"
}

stage_latest_xray() {
    local xray_arch archive_url digest_url expected_hash hashes
    XRAY_VERSION="${PHOENIX_XRAY_VERSION:-$(resolve_latest_xray_version)}" || {
        echo -e "${red}Failed to resolve the latest Xray-core release; installation aborted before changing the current panel.${plain}"
        exit 1
    }
    case "$(arch)" in
        amd64) xray_arch="64" ;;
        386) xray_arch="32" ;;
        arm64) xray_arch="arm64-v8a" ;;
        armv7) xray_arch="arm32-v7a" ;;
        armv6) xray_arch="arm32-v6" ;;
        armv5) xray_arch="arm32-v5" ;;
        s390x) xray_arch="s390x" ;;
        *) echo -e "${red}Unsupported architecture for Xray-core: $(arch)${plain}"; exit 1 ;;
    esac
    archive_url="https://github.com/XTLS/Xray-core/releases/download/${XRAY_VERSION}/Xray-linux-${xray_arch}.zip"
    digest_url="${archive_url}.dgst"
    xray_install_archive="$(mktemp "/tmp/xray-${XRAY_VERSION#v}.XXXXXX.zip")" || exit 1
    xray_install_digest="$(mktemp "/tmp/xray-${XRAY_VERSION#v}.XXXXXX.dgst")" || {
        rm -f "$xray_install_archive"
        xray_install_archive=""
        exit 1
    }
    if ! curl -4fsSL --retry 3 --proto '=https' --proto-redir '=https' --tlsv1.2 -o "$xray_install_archive" "$archive_url" || \
       ! curl -4fsSL --retry 3 --proto '=https' --proto-redir '=https' --tlsv1.2 -o "$xray_install_digest" "$digest_url"; then
        rm -f "$xray_install_archive" "$xray_install_digest"
        xray_install_archive=""
        xray_install_digest=""
        echo -e "${red}Failed to download latest Xray-core ${XRAY_VERSION} and its SHA-256 digest; installation aborted before changing the current panel.${plain}"
        exit 1
    fi
    hashes="$(extract_xray_sha256 "$xray_install_digest")"
    if [[ "$(printf '%s\n' "$hashes" | sed '/^$/d' | wc -l)" -ne 1 ]]; then
        rm -f "$xray_install_archive" "$xray_install_digest"
        xray_install_archive=""
        xray_install_digest=""
        echo -e "${red}Latest Xray-core ${XRAY_VERSION} did not publish one valid SHA-256 digest; installation aborted.${plain}"
        exit 1
    fi
    expected_hash="${hashes//$'\n'/}"
    if ! verify_sha256_file "$expected_hash" "$xray_install_archive"; then
        rm -f "$xray_install_archive" "$xray_install_digest"
        xray_install_archive=""
        xray_install_digest=""
        echo -e "${red}Latest Xray-core ${XRAY_VERSION} SHA-256 verification failed; installation aborted.${plain}"
        exit 1
    fi
    rm -f "$xray_install_digest"
    xray_install_digest=""
    if ! unzip -tq "$xray_install_archive" > /dev/null 2>&1; then
        rm -f "$xray_install_archive"
        xray_install_archive=""
        echo -e "${red}Failed to validate latest Xray-core ${XRAY_VERSION}; installation aborted before changing the current panel.${plain}"
        exit 1
    fi
    echo -e "${green}Staged latest Xray-core ${XRAY_VERSION}${plain}"
}

install_staged_xray() {
    local extract_dir target
    if [[ -z "$xray_install_archive" ]]; then
        echo -e "${red}No staged Xray-core archive is available.${plain}"
        exit 1
    fi
    extract_dir="$(mktemp -d "/tmp/xray-extract.XXXXXX")" || exit 1
    if ! unzip -q "$xray_install_archive" -d "$extract_dir" || [[ ! -f "$extract_dir/xray" ]]; then
        rm -rf "$extract_dir" "$xray_install_archive"
        xray_install_archive=""
        echo -e "${red}Failed to extract latest Xray-core ${XRAY_VERSION}; installation aborted.${plain}"
        exit 1
    fi
    target="bin/xray-linux-$(arch)"
    if ! install -m 0755 "$extract_dir/xray" "$target"; then
        rm -rf "$extract_dir" "$xray_install_archive"
        xray_install_archive=""
        echo -e "${red}Failed to install latest Xray-core ${XRAY_VERSION}; installation aborted.${plain}"
        exit 1
    fi
    rm -rf "$extract_dir" "$xray_install_archive"
    xray_install_archive=""
    echo -e "${green}Installed latest Xray-core ${XRAY_VERSION}${plain}"
}

installer_env_file_path() {
    case "${release}" in
        ubuntu | debian | armbian) printf '%s\n' /etc/default/x-ui ;;
        arch | manjaro | parch | alpine) printf '%s\n' /etc/conf.d/x-ui ;;
        *) printf '%s\n' /etc/sysconfig/x-ui ;;
    esac
}

# Read one simple EnvironmentFile assignment without sourcing it. An installer
# must not execute shell content left by a partial/old installation merely to
# discover where its data lives.
installer_env_value() {
    local key="$1" env_file value
    env_file="$(installer_env_file_path)"
    [[ -r "${env_file}" ]] || return 0
    value="$(sed -n -E "s/^[[:space:]]*(export[[:space:]]+)?${key}[[:space:]]*=[[:space:]]*//p" "${env_file}" | head -n 1)"
    value="${value%$'\r'}"
    case "${value}" in
        \"*\") value="${value#\"}"; value="${value%\"}" ;;
        \'*\') value="${value#\'}"; value="${value%\'}" ;;
    esac
    printf '%s\n' "${value}"
}

# A missing binary/unit is not proof of a fresh host. Reinstalling over the
# surviving database or a systemd drop-in makes the installer silently restore
# old accounts/settings and can start the new binary with an obsolete path.
# Refuse that ambiguous state unless the administrator explicitly requests a
# recovery install.
guard_orphaned_panel_state() {
    local env_file data_dir old_folder artifact
    PHOENIX_ORPHANED_STATE_RECOVERY=0
    env_file="$(installer_env_file_path)"
    data_dir="${XUI_DB_FOLDER:-$(installer_env_value XUI_DB_FOLDER)}"
    data_dir="${data_dir:-/etc/x-ui}"
    old_folder="${XUI_MAIN_FOLDER:-$(installer_env_value XUI_MAIN_FOLDER)}"
    old_folder="${old_folder:-/usr/local/x-ui}"
    local leftovers=()
    for artifact in "${data_dir}" "${old_folder}" "${env_file}" /etc/systemd/system/x-ui.service /etc/systemd/system/x-ui.service.d; do
        [[ -e "${artifact}" || -L "${artifact}" ]] && leftovers+=("${artifact}")
    done
    [[ ${#leftovers[@]} -gt 0 ]] || return 0
    if [[ "${PHOENIX_RECOVER_ORPHANED_INSTALL:-0}" == "1" ]]; then
        PHOENIX_ORPHANED_STATE_RECOVERY=1
        echo -e "${yellow}Continuing with explicitly requested recovery install over: ${leftovers[*]}${plain}"
        return 0
    fi
    echo -e "${red}Residual PHOENIX files were found, so this is not a clean installation:${plain}" >&2
    printf '  %s\n' "${leftovers[@]}" >&2
    echo -e "${yellow}Run 'phoenix uninstall' to remove the broken/old installation, then rerun the installer.${plain}" >&2
    echo -e "${yellow}If you deliberately need to recover that exact data, rerun with PHOENIX_RECOVER_ORPHANED_INSTALL=1.${plain}" >&2
    return 1
}

# A partial/manual uninstall can leave a systemd drop-in or an EnvironmentFile
# that redirects the replacement service to a deleted Xray bin directory. The
# panel process itself remains active in that state, but can never render the
# expected ${xui_folder}/bin/config.json. A recovery install must use the new
# release's unit and default bin path; database settings are deliberately kept.
prepare_reinstall_runtime() {
    local env_file unit_dir

    if [[ "${release}" == "alpine" ]]; then
        rc-service x-ui stop > /dev/null 2>&1 || true
    else
        systemctl stop x-ui.service > /dev/null 2>&1 || true
        for unit_dir in /etc/systemd/system /run/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
            [[ -d "${unit_dir}" ]] || continue
            if [[ -d "${unit_dir}/x-ui.service.d" ]]; then
                rm -rf -- "${unit_dir}/x-ui.service.d"
                echo -e "${yellow}Removed stale x-ui.service override from ${unit_dir}.${plain}"
            fi
        done
        systemctl daemon-reload > /dev/null 2>&1 || true
        systemctl reset-failed x-ui.service > /dev/null 2>&1 || true
    fi

    # Preserve XUI_DB_* so an explicitly chosen local/custom PostgreSQL store
    # remains available, but an old relative/absolute binary path must never
    # survive into a newly extracted panel tree.
    for env_file in /etc/default/x-ui /etc/conf.d/x-ui /etc/sysconfig/x-ui; do
        [[ -f "${env_file}" ]] || continue
        if grep -Eq '^[[:space:]]*(export[[:space:]]+)?(XUI_BIN_FOLDER|XUI_MAIN_FOLDER)[[:space:]]*=' "${env_file}"; then
            sed -i -E '/^[[:space:]]*(export[[:space:]]+)?(XUI_BIN_FOLDER|XUI_MAIN_FOLDER)[[:space:]]*=/d' "${env_file}"
            echo -e "${yellow}Removed stale XUI binary-path override from ${env_file}.${plain}"
        fi
    done
}

install_x-ui() {
    cd ${xui_folder%/x-ui}/

    # A launcher from an older release still routes `phoenix update` through
    # this installer. Never let that compatibility path remove a live panel
    # tree: hand it to the release-matched transactional updater before any
    # stop, rm, or extraction occurs. Fresh installs retain the installer flow.
    if [[ -f "${xui_folder}/x-ui" && "${PHOENIX_FORCE_INSTALL:-0}" != "1" ]]; then
        local update_tmp update_rc
        update_tmp="$(mktemp /tmp/phoenix-update.XXXXXX.sh)" || return 1
        if ! phoenix_raw_fetch "$update_tmp" update.sh; then
            rm -f "$update_tmp"
            echo -e "${red}Failed to download the transactional updater; existing installation was not touched.${plain}"
            return 1
        fi
        env PHOENIX_TAG="${phoenix_ref}" bash "$update_tmp"
        update_rc=$?
        rm -f "$update_tmp"
        return "$update_rc"
    fi

    if ! guard_orphaned_panel_state; then
        return 1
    fi
    if [[ "${PHOENIX_ORPHANED_STATE_RECOVERY:-0}" == "1" ]]; then
        prepare_reinstall_runtime
    fi

    # Download resources
    if [ $# == 0 ]; then
        tag_version="${PHOENIX_TAG:-$(phoenix_latest_tag)}"
        if [[ ! -n "$tag_version" ]]; then
            echo -e "${red}Failed to fetch PHOENIX version (GitHub API and redirect fallback failed).${plain}"
            echo -e "${yellow}Hint: Set PHOENIX_TAG=vX.Y.Z-phoenix or PHOENIX_GITHUB_MIRROR/PHOENIX_PROXY_URL and retry.${plain}"
            exit 1
        fi
        if ! valid_phoenix_release_tag "$tag_version"; then
            echo -e "${red}Refusing invalid PHOENIX release tag; installation aborted.${plain}"
            exit 1
        fi
        echo -e "Got x-ui latest version: ${tag_version}, beginning the installation..."
        phoenix_fetch_file "${xui_folder}-linux-$(arch).tar.gz" "https://github.com/${PHOENIX_REPO}/releases/download/${tag_version}/x-ui-linux-$(arch).tar.gz"
        if [[ $? -ne 0 ]]; then
            echo -e "${red}Downloading x-ui failed, please be sure that your server can access GitHub ${plain}"
            exit 1
        fi
    else
        tag_version=$1
        if ! valid_phoenix_release_tag "$tag_version"; then
            echo -e "${red}Refusing invalid PHOENIX release tag; installation aborted.${plain}"
            exit 1
        fi
        tag_version_numeric=${tag_version#v}
        min_version="2.3.5"

        if [[ "$(printf '%s\n' "$min_version" "$tag_version_numeric" | sort -V | head -n1)" != "$min_version" ]]; then
            echo -e "${red}Please use a newer version (at least v2.3.5). Exiting installation.${plain}"
            exit 1
        fi

        url="https://github.com/${PHOENIX_REPO}/releases/download/${tag_version}/x-ui-linux-$(arch).tar.gz"
        echo -e "Beginning to install x-ui $1"
        phoenix_fetch_file "${xui_folder}-linux-$(arch).tar.gz" "${url}"
        if [[ $? -ne 0 ]]; then
            echo -e "${red}Download x-ui $1 failed, please check if the version exists ${plain}"
            exit 1
        fi
    fi

    if ! valid_phoenix_release_tag "$tag_version"; then
        echo -e "${red}Refusing invalid PHOENIX release tag; installation aborted.${plain}"
        exit 1
    fi
    archive_path="${xui_folder}-linux-$(arch).tar.gz"
    if ! verify_panel_release_archive "$archive_path" "$tag_version"; then
        rm -f "$archive_path"
        echo -e "${red}Downloaded x-ui archive failed SHA-256 verification; installation aborted before changing the current panel.${plain}"
        exit 1
    fi

    # Stage the current core before any service stop or directory replacement.
    stage_latest_xray
    phoenix_raw_fetch /usr/bin/x-ui-temp x-ui.sh
    if [[ ! -s /usr/bin/x-ui-temp ]]; then
        echo -e "${red}Failed to download x-ui.sh${plain}"
        exit 1
    fi

    # Stop x-ui service and remove old resources
    if [[ -e ${xui_folder}/ ]]; then
        if [[ $release == "alpine" ]]; then
            rc-service x-ui stop
        else
            systemctl stop x-ui
        fi
        # Kill any leftover mtg (MTProto) sidecars. x-ui runs them outside its own
        # lifecycle, so on Linux a stale one can survive the stop and keep holding
        # an inbound port with an outdated secret, silently breaking new clients.
        # The freshly installed panel respawns a clean mtg per inbound on start.
        pkill -f 'mtg-linux-[^ ]* run ' > /dev/null 2>&1 || true
        rm ${xui_folder}/ -rf
    fi

    # Extract resources and set permissions
    tar zxvf x-ui-linux-$(arch).tar.gz
    rm x-ui-linux-$(arch).tar.gz -f

    cd x-ui
    if [[ -f sha256sums.txt ]] && command -v sha256sum >/dev/null 2>&1; then
        if ! grep '  x-ui$' sha256sums.txt | sha256sum -c --status; then
            echo -e "${red}SHA-256 checksum verification failed for x-ui binary; aborting installation.${plain}"
            exit 1
        fi
    fi
    # Replace any stale core bundled in the panel archive.
    install_staged_xray
    chmod +x x-ui
    chmod +x x-ui.sh

    # Check the system's architecture and rename the file accordingly
    if [[ $(arch) == "armv5" || $(arch) == "armv6" || $(arch) == "armv7" ]]; then
        mv bin/xray-linux-$(arch) bin/xray-linux-arm32
        chmod +x bin/xray-linux-arm32
        if [[ -f bin/mtg-linux-$(arch) ]]; then
            mv bin/mtg-linux-$(arch) bin/mtg-linux-arm
            chmod +x bin/mtg-linux-arm
        fi
    fi
    if [[ $(arch) == "armv5" || $(arch) == "armv6" || $(arch) == "armv7" ]]; then
        chmod +x x-ui bin/xray-linux-arm32
    else
        chmod +x x-ui bin/xray-linux-$(arch)
    fi
    if [[ -f bin/mtg-linux-arm ]]; then
        chmod +x bin/mtg-linux-arm
    elif [[ -f bin/mtg-linux-$(arch) ]]; then
        chmod +x bin/mtg-linux-$(arch)
    fi

    # Update phoenix / x-ui cli and set permissions
    mv -f /usr/bin/x-ui-temp /usr/bin/x-ui
    chmod +x /usr/bin/x-ui
    cp -f /usr/bin/x-ui /usr/bin/phoenix
    chmod +x /usr/bin/phoenix
    mkdir -p /var/log/x-ui
    if ! config_after_install; then
        echo -e "${red}Panel configuration or database migration failed; installation stopped before starting x-ui.${plain}"
        exit 1
    fi

    # Etckeeper compatibility
    if [ -d "/etc/.git" ]; then
        if [ -f "/etc/.gitignore" ]; then
            if ! grep -q "x-ui/x-ui.db" "/etc/.gitignore"; then
                echo "" >> "/etc/.gitignore"
                echo "x-ui/x-ui.db" >> "/etc/.gitignore"
                echo -e "${green}Added x-ui.db to /etc/.gitignore for etckeeper${plain}"
            fi
        else
            echo "x-ui/x-ui.db" > "/etc/.gitignore"
            echo -e "${green}Created /etc/.gitignore and added x-ui.db for etckeeper${plain}"
        fi
    fi

    if [[ $release == "alpine" ]]; then
        phoenix_raw_fetch /etc/init.d/x-ui x-ui.rc > /dev/null 2>&1
        if [[ $? -ne 0 ]]; then
            echo -e "${red}Failed to download x-ui.rc${plain}"
            exit 1
        fi
        chmod +x /etc/init.d/x-ui
        rc-update add x-ui
        rc-service x-ui start
    else
        # Install systemd service file
        service_installed=false

        if [ -f "x-ui.service" ]; then
            echo -e "${green}Found x-ui.service in extracted files, installing...${plain}"
            cp -f x-ui.service ${xui_service}/ > /dev/null 2>&1
            if [[ $? -eq 0 ]]; then
                service_installed=true
            fi
        fi

        if [ "$service_installed" = false ]; then
            case "${release}" in
                ubuntu | debian | armbian)
                    if [ -f "x-ui.service.debian" ]; then
                        echo -e "${green}Found x-ui.service.debian in extracted files, installing...${plain}"
                        cp -f x-ui.service.debian ${xui_service}/x-ui.service > /dev/null 2>&1
                        if [[ $? -eq 0 ]]; then
                            service_installed=true
                        fi
                    fi
                    ;;
                arch | manjaro | parch)
                    if [ -f "x-ui.service.arch" ]; then
                        echo -e "${green}Found x-ui.service.arch in extracted files, installing...${plain}"
                        cp -f x-ui.service.arch ${xui_service}/x-ui.service > /dev/null 2>&1
                        if [[ $? -eq 0 ]]; then
                            service_installed=true
                        fi
                    fi
                    ;;
                *)
                    if [ -f "x-ui.service.rhel" ]; then
                        echo -e "${green}Found x-ui.service.rhel in extracted files, installing...${plain}"
                        cp -f x-ui.service.rhel ${xui_service}/x-ui.service > /dev/null 2>&1
                        if [[ $? -eq 0 ]]; then
                            service_installed=true
                        fi
                    fi
                    ;;
            esac
        fi

        # If service file not found in tar.gz, download from GitHub
        if [ "$service_installed" = false ]; then
            echo -e "${yellow}Service files not found in tar.gz, downloading from GitHub...${plain}"
            case "${release}" in
                ubuntu | debian | armbian)
                    phoenix_raw_fetch "${xui_service}/x-ui.service" x-ui.service.debian > /dev/null 2>&1
                    ;;
                arch | manjaro | parch)
                    phoenix_raw_fetch "${xui_service}/x-ui.service" x-ui.service.arch > /dev/null 2>&1
                    ;;
                *)
                    phoenix_raw_fetch "${xui_service}/x-ui.service" x-ui.service.rhel > /dev/null 2>&1
                    ;;
            esac

            if [[ $? -ne 0 ]]; then
                echo -e "${red}Failed to install x-ui.service from GitHub${plain}"
                exit 1
            fi
            service_installed=true
        fi

        if [ "$service_installed" = true ]; then
            echo -e "${green}Setting up systemd unit...${plain}"
            chown root:root ${xui_service}/x-ui.service > /dev/null 2>&1
            chmod 644 ${xui_service}/x-ui.service > /dev/null 2>&1
            systemctl daemon-reload
            systemctl enable x-ui
            systemctl start x-ui
        else
            echo -e "${red}Failed to install x-ui.service file${plain}"
            exit 1
        fi
    fi

    if ! verify_started_panel_runtime; then
        show_runtime_failure_diagnostics
        echo -e "${red}PHOENIX was installed but its runtime verification failed. Fix the diagnostic above before using the panel.${plain}"
        exit 1
    fi

    echo -e "${green}PHOENIX ${tag_version}${plain} installation finished, it is running now..."
    echo -e ""
    echo -e "┌───────────────────────────────────────────────────────┐
│  ${blue}phoenix control menu usages (subcommands):${plain}           │
│                                                       │
│  ${blue}phoenix${plain}           - Admin Management Script          │
│  ${blue}phoenix start${plain}     - Start                            │
│  ${blue}phoenix stop${plain}      - Stop                             │
│  ${blue}phoenix restart${plain}   - Restart                          │
│  ${blue}phoenix status${plain}    - Current Status                   │
│  ${blue}phoenix settings${plain}  - Current Settings                 │
│  ${blue}phoenix enable${plain}    - Enable Autostart on OS Startup   │
│  ${blue}phoenix disable${plain}   - Disable Autostart on OS Startup  │
│  ${blue}phoenix log${plain}       - Check logs                       │
│  ${blue}phoenix banlog${plain}    - Check Fail2ban ban logs          │
│  ${blue}phoenix update${plain}    - Update                           │
│  ${blue}phoenix legacy${plain}    - Legacy version                   │
│  ${blue}phoenix install${plain}   - Install                          │
│  ${blue}phoenix uninstall${plain} - Uninstall                        │
└───────────────────────────────────────────────────────┘"
}

echo -e "${green}Running...${plain}"
if ! install_base; then
    echo -e "${red}Failed to refresh package metadata or install the base runtime prerequisites.${plain}"
    exit 1
fi
if ! verify_runtime_prerequisites; then
    echo -e "${red}Runtime prerequisite check failed; installation aborted.${plain}"
    exit 1
fi
# OpenVPN inbounds are served by a host-side OpenVPN daemon. Install and
# validate the dependency during both fresh installs and updates so a valid
# .ovpn profile never points at a panel whose VPN listener is silently absent.
if ! install_openvpn; then
    echo -e "${red}OpenVPN setup failed; installation aborted. Fix the prerequisite above and rerun this installer.${plain}"
    exit 1
fi
if ! install_l2tp_ipsec; then
    echo -e "${red}L2TP/IPsec setup failed; installation aborted. Fix the prerequisite above and rerun this installer.${plain}"
    exit 1
fi
if ! install_pppvpn; then
    echo -e "${red}SSTP/PPTP setup failed; installation aborted. Fix the prerequisite above and rerun this installer.${plain}"
    exit 1
fi
install_x-ui $1
