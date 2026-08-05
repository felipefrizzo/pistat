#!/usr/bin/env bash
#
# Capture a snapshot of the /proc and /sys files pistat's collectors read, so
# they can be replayed as test fixtures on any machine.
#
# Runs unprivileged. Reads only; nothing is modified on the host.
#
# Usage:
#   ./capture-fixtures.sh [output-directory]
#
# Environment:
#   PISTAT_CAPTURE_CMDLINE=1   also capture /proc/<pid>/cmdline (may contain
#                              secrets passed as process arguments; off by default)

set -euo pipefail

readonly OUT_ROOT="${1:-$PWD}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
readonly STAMP
readonly NAME="pistat-fixtures-${STAMP}"
readonly DEST="${OUT_ROOT}/${NAME}"
readonly REPORT="${DEST}/REPORT.txt"

# Reading an arbitrary sysfs attribute can block indefinitely if a driver
# misbehaves, so every read is bounded where coreutils' timeout is available.
readonly READ_TIMEOUT=2

if command -v timeout >/dev/null 2>&1; then
	read_file() { timeout "${READ_TIMEOUT}" cat "$@"; }
else
	read_file() { cat "$@"; }
fi

mkdir -p "${DEST}"

# ---------------------------------------------------------------------------
# helpers
# ---------------------------------------------------------------------------

log() { printf '%s\n' "$*" >>"${REPORT}"; }

# capture SRC — copy SRC into the fixture tree, preserving its absolute path.
capture() {
	local src="$1"
	[ -r "${src}" ] || return 0

	local dst="${DEST}/tree${src}"
	mkdir -p "$(dirname "${dst}")"

	if read_file "${src}" >"${dst}" 2>/dev/null; then
		return 0
	fi

	rm -f "${dst}"
	log "  UNREADABLE ${src}"
	return 0
}

# capture_glob PATTERN... — capture every regular file matching the patterns.
#
# Unmatched patterns are normal: sysfs layout varies by kernel and board, so a
# miss must never fail the run.
capture_glob() {
	local pattern path
	for pattern in "$@"; do
		for path in ${pattern}; do
			if [ -f "${path}" ]; then
				capture "${path}"
			fi
		done
	done
	return 0
}

# probe LABEL PATH — record whether a candidate data source exists, and its value.
probe() {
	local label="$1" path="$2"

	if [ ! -e "${path}" ]; then
		log "  ${label}: ABSENT (${path})"
		return 0
	fi
	if [ ! -r "${path}" ]; then
		log "  ${label}: PRESENT BUT UNREADABLE by $(id -un) (${path})"
		return 0
	fi

	local value
	value="$(read_file "${path}" 2>/dev/null | tr -d '\0' | head -n 1 || true)"
	log "  ${label}: ${value} (${path})"
	return 0
}

# read_line PATH — first line of PATH, NULs stripped, or a fallback marker.
read_line() {
	local path="$1" fallback="${2:-n/a}"

	if [ -r "${path}" ]; then
		read_file "${path}" 2>/dev/null | tr -d '\0' | head -n 1 || printf '%s' "${fallback}"
	else
		printf '%s' "${fallback}"
	fi
}

# ---------------------------------------------------------------------------
# host identity
# ---------------------------------------------------------------------------

log "pistat fixture capture — ${STAMP}"
log ""
log "== host =="
log "  uname -m:        $(uname -m)"
log "  uname -r:        $(uname -r)"
log "  uname -v:        $(uname -v)"
log "  dpkg arch:       $(dpkg --print-architecture 2>/dev/null || echo 'n/a')"
log "  userland bits:   $(getconf LONG_BIT)"
log "  CLK_TCK:         $(getconf CLK_TCK)"
log "  page size:       $(getconf PAGESIZE)"
log "  model:           $(read_line /proc/device-tree/model)"
log "  /etc/rpi-issue:  $(read_line /etc/rpi-issue 'absent (not Raspberry Pi OS)')"
log "  running as:      $(id -un) (uid $(id -u), groups: $(id -Gn | tr ' ' ','))"
log ""

capture /etc/os-release
capture /proc/version
capture /proc/cmdline
capture /proc/device-tree/model
capture /proc/device-tree/compatible

# ---------------------------------------------------------------------------
# throttle / undervoltage — the open question
#
# Three possible sources, in descending order of preference. We want the one
# that works without elevated privileges and without shelling out.
# ---------------------------------------------------------------------------

log "== throttle / undervoltage sources =="

probe "firmware sysfs" /sys/devices/platform/soc/soc:firmware/get_throttled
probe "firmware sysfs (alt)" /sys/devices/platform/soc/soc:firmware/get_throttled_alt

for hwmon in /sys/class/hwmon/hwmon*; do
	[ -d "${hwmon}" ] || continue

	hwmon_name="$(read_line "${hwmon}/name" '?')"

	hwmon_attrs=""
	for attr in "${hwmon}"/*; do
		hwmon_attrs="${hwmon_attrs}$(basename "${attr}") "
	done

	log "  hwmon $(basename "${hwmon}") name=${hwmon_name} attrs=${hwmon_attrs}"
done

if command -v vcgencmd >/dev/null 2>&1; then
	log "  vcgencmd:        $(command -v vcgencmd)"
	log "  vcgencmd get_throttled: $(vcgencmd get_throttled 2>&1 || echo 'FAILED')"
	log "  vcgencmd measure_temp:  $(vcgencmd measure_temp 2>&1 || echo 'FAILED')"
else
	log "  vcgencmd:        NOT INSTALLED"
fi

if [ -e /dev/vcio ]; then
	log "  /dev/vcio:       $(stat -c '%A %U:%G' /dev/vcio 2>/dev/null || echo '?')"
else
	log "  /dev/vcio:       ABSENT"
fi

capture_glob '/sys/devices/platform/soc/soc:firmware/get_throttled' \
	'/sys/class/hwmon/hwmon*/name' \
	'/sys/class/hwmon/hwmon*/in*_lcrit_alarm' \
	'/sys/class/hwmon/hwmon*/in*_input' \
	'/sys/class/hwmon/hwmon*/temp*_input' \
	'/sys/class/hwmon/hwmon*/temp*_label' \
	'/sys/class/hwmon/hwmon*/curr*_input'
log ""

# ---------------------------------------------------------------------------
# thermal and clocks
# ---------------------------------------------------------------------------

log "== thermal =="
for zone in /sys/class/thermal/thermal_zone*; do
	[ -d "${zone}" ] || continue
	log "  $(basename "${zone}") type=$(read_line "${zone}/type") temp=$(read_line "${zone}/temp")"
done
capture_glob '/sys/class/thermal/thermal_zone*/type' \
	'/sys/class/thermal/thermal_zone*/temp'
log ""

log "== cpufreq =="
if [ -d /sys/devices/system/cpu/cpu0/cpufreq ]; then
	log "  present, governor=$(read_line /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor)"
else
	log "  ABSENT — no cpufreq sysfs, clock must come from elsewhere"
fi
capture_glob '/sys/devices/system/cpu/cpu*/cpufreq/scaling_cur_freq' \
	'/sys/devices/system/cpu/cpu*/cpufreq/scaling_min_freq' \
	'/sys/devices/system/cpu/cpu*/cpufreq/scaling_max_freq' \
	'/sys/devices/system/cpu/cpu*/cpufreq/cpuinfo_min_freq' \
	'/sys/devices/system/cpu/cpu*/cpufreq/cpuinfo_max_freq' \
	'/sys/devices/system/cpu/cpu*/cpufreq/scaling_governor'
capture /sys/devices/system/cpu/online
capture /sys/devices/system/cpu/present
log ""

# ---------------------------------------------------------------------------
# cpu, memory, load
# ---------------------------------------------------------------------------

capture /proc/stat
capture /proc/cpuinfo
capture /proc/meminfo
capture /proc/vmstat
capture /proc/loadavg
capture /proc/uptime
capture /proc/pressure/cpu
capture /proc/pressure/memory
capture /proc/pressure/io

# ---------------------------------------------------------------------------
# disk
#
# Two samples a second apart, so rate calculation and counter-delta logic can
# be exercised against real data rather than synthetic numbers.
# ---------------------------------------------------------------------------

capture /proc/diskstats
capture /proc/partitions
capture /proc/mounts
capture /proc/self/mountinfo
capture_glob '/sys/block/*/stat' \
	'/sys/block/*/size' \
	'/sys/block/*/queue/hw_sector_size' \
	'/sys/block/*/removable'

# ---------------------------------------------------------------------------
# network
#
# MAC addresses are deliberately not captured.
# ---------------------------------------------------------------------------

capture /proc/net/dev
capture /proc/net/snmp
capture_glob '/sys/class/net/*/statistics/*' \
	'/sys/class/net/*/operstate' \
	'/sys/class/net/*/mtu' \
	'/sys/class/net/*/type' \
	'/sys/class/net/*/speed'

# ---------------------------------------------------------------------------
# processes
# ---------------------------------------------------------------------------

for pid_dir in /proc/[0-9]*; do
	pid="$(basename "${pid_dir}")"
	capture "/proc/${pid}/stat"
	capture "/proc/${pid}/status"
	if [ "${PISTAT_CAPTURE_CMDLINE:-0}" = "1" ]; then
		capture "/proc/${pid}/cmdline"
	fi
done

if [ "${PISTAT_CAPTURE_CMDLINE:-0}" != "1" ]; then
	log "== processes =="
	log "  /proc/<pid>/cmdline SKIPPED (set PISTAT_CAPTURE_CMDLINE=1 to include)"
	log ""
fi

# ---------------------------------------------------------------------------
# second sample, for delta-based collectors
# ---------------------------------------------------------------------------

sleep 1
for path in /proc/stat /proc/diskstats /proc/net/dev; do
	dst="${DEST}/tree-t1${path}"
	mkdir -p "$(dirname "${dst}")"
	read_file "${path}" >"${dst}" 2>/dev/null || true
done

# ---------------------------------------------------------------------------
# package
# ---------------------------------------------------------------------------

log "== capture summary =="
log "  files: $(find "${DEST}" -type f | wc -l)"
log "  size:  $(du -sh "${DEST}" | cut -f1)"

tar -czf "${DEST}.tar.gz" -C "${OUT_ROOT}" "${NAME}"
rm -rf "${DEST:?}"

cat <<EOF

Capture complete.

  archive: ${DEST}.tar.gz

Inspect it before sharing — it contains your process list, mount points and
network interface names:

  tar -xzf ${DEST}.tar.gz && cat ${NAME}/REPORT.txt

EOF
