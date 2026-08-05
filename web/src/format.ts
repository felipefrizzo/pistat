import type { Reading, Unit } from "./api";

const BYTE_UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];
const RATE_UNITS = ["B/s", "KiB/s", "MiB/s", "GiB/s"];

/** formatBytes renders a byte count at three significant figures. */
export function formatBytes(bytes: number): string {
  return scale(bytes, BYTE_UNITS);
}

export function formatRate(bps: number): string {
  return scale(bps, RATE_UNITS);
}

function scale(value: number, units: string[]): string {
  let scaled = value;
  let unit = 0;

  while (scaled >= 1024 && unit < units.length - 1) {
    scaled /= 1024;
    unit += 1;
  }

  const decimals = scaled >= 100 ? 0 : scaled >= 10 ? 1 : 2;
  return `${scaled.toFixed(decimals)} ${units[unit]}`;
}

export function formatDuration(seconds: number): string {
  if (seconds < 60) {
    return `${seconds.toFixed(0)}s`;
  }
  if (seconds < 3600) {
    return `${Math.floor(seconds / 60)}m ${Math.floor(seconds % 60)}s`;
  }
  if (seconds < 86400) {
    const hours = Math.floor(seconds / 3600);
    const minutes = Math.floor((seconds % 3600) / 60);
    return `${hours}h ${minutes}m`;
  }
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  return `${days}d ${hours}h`;
}

export function formatValue(value: Reading, unit: Unit): string {
  if (value === null || Number.isNaN(value)) {
    return "—";
  }

  switch (unit) {
    case "percent":
      return `${value.toFixed(1)}%`;
    case "bytes":
      return formatBytes(value);
    case "bps":
      return formatRate(value);
    case "celsius":
      return `${value.toFixed(1)}°C`;
    case "hertz":
      return `${(value / 1e6).toFixed(0)} MHz`;
    case "seconds":
      return formatDuration(value);
    case "bool":
      return value === 0 ? "no" : "yes";
  }
}
