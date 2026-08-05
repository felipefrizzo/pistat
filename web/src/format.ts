import type { Reading, Unit } from "./api";

const BYTE_UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];

/** formatBytes renders a byte count at three significant figures. */
export function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;

  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }

  const decimals = value >= 100 ? 0 : value >= 10 ? 1 : 2;
  return `${value.toFixed(decimals)} ${BYTE_UNITS[unit]}`;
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
    case "celsius":
      return `${value.toFixed(1)}°C`;
    case "hertz":
      return `${(value / 1e6).toFixed(0)} MHz`;
    case "bool":
      return value === 0 ? "no" : "yes";
  }
}
