import type { Frame, Reading, SeriesMeta, Snapshot } from "./api";

/**
 * Timeline holds the samples the browser currently has, in the same columnar
 * layout the server sends and the chart library consumes, so no row/column
 * transpose ever happens.
 */
export class Timeline {
  readonly meta: SeriesMeta[];
  readonly stepMillis: number;

  /** Seconds since the epoch, which is the unit uPlot's time axis expects. */
  private readonly seconds: number[];
  private readonly columns: Reading[][];
  private readonly capacity: number;
  private readonly index: Map<string, number>;

  private constructor(snapshot: Snapshot, capacity: number) {
    this.meta = snapshot.series.map(({ key, label, unit }) => ({
      key,
      label,
      unit,
    }));
    this.stepMillis = snapshot.step_ms;
    this.capacity = capacity;
    this.seconds = snapshot.t.map((millis) => millis / 1000);
    this.columns = snapshot.series.map((series) => series.v.slice());
    this.index = new Map(this.meta.map((series, i) => [series.key, i]));
  }

  static from(snapshot: Snapshot, capacity: number): Timeline {
    return new Timeline(snapshot, capacity);
  }

  /**
   * Append accepts a live frame. Frames arriving for a different series layout
   * — which only happens if the daemon restarted under a running page — are
   * ignored, and the caller reloads.
   */
  append(frame: Frame): boolean {
    if (frame.v.length !== this.columns.length) {
      return false;
    }

    this.seconds.push(frame.t / 1000);
    frame.v.forEach((value, i) => this.columns[i].push(value));

    const excess = this.seconds.length - this.capacity;
    if (excess > 0) {
      this.seconds.splice(0, excess);
      this.columns.forEach((column) => column.splice(0, excess));
    }

    return true;
  }

  /** latest is the most recent reading of a series, or null. */
  latest(key: string): Reading {
    const column = this.columnOf(key);
    return column ? (column[column.length - 1] ?? null) : null;
  }

  columnOf(key: string): Reading[] | undefined {
    const i = this.index.get(key);
    return i === undefined ? undefined : this.columns[i];
  }

  /** keysMatching selects series by key prefix, preserving server order. */
  keysMatching(prefix: string): SeriesMeta[] {
    return this.meta.filter((series) => series.key.startsWith(prefix));
  }

  /** chartData shapes the named series for uPlot: x axis first, then columns. */
  chartData(keys: string[]): (number[] | Reading[])[] {
    return [this.seconds, ...keys.map((key) => this.columnOf(key) ?? [])];
  }

  get length(): number {
    return this.seconds.length;
  }
}
