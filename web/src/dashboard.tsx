import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";

import { fetchSnapshot, logout, type Frame, type Tier } from "./api";
import { Chart, type ChartSeries } from "./chart";
import { formatValue } from "./format";
import { Timeline } from "./timeline";

/** Retained points per tier, matching the server's ring buffer. */
const CAPACITY: Record<Tier, number> = { live: 300, history: 2160 };

const CORE_COLOURS = ["#7aa2f7", "#9ece6a", "#e0af68", "#bb9af7", "#f7768e", "#7dcfff"];

type Status = "connecting" | "live" | "reconnecting";

interface DashboardProps {
  onSignedOut: () => void;
}

export function Dashboard({ onSignedOut }: DashboardProps) {
  const [tier, setTier] = useState<Tier>("live");
  const [timeline, setTimeline] = useState<Timeline | null>(null);
  const [status, setStatus] = useState<Status>("connecting");
  const [error, setError] = useState<string | null>(null);

  // Bumped on every appended frame. The Timeline mutates in place to avoid
  // copying every column once a second; this is what tells Preact to re-render.
  const [revision, setRevision] = useState(0);
  const current = useRef<Timeline | null>(null);

  useEffect(() => {
    let cancelled = false;

    setTimeline(null);
    fetchSnapshot(tier)
      .then((snapshot) => {
        if (cancelled) {
          return;
        }
        const loaded = Timeline.from(snapshot, CAPACITY[tier]);
        current.current = loaded;
        setTimeline(loaded);
        setError(null);
      })
      .catch((cause: Error) => !cancelled && setError(cause.message));

    return () => {
      cancelled = true;
    };
  }, [tier]);

  useEffect(() => {
    // Only the live tier is a tail of the present; the history tier is a fixed
    // window that the server rewrites every ten seconds.
    if (tier !== "live") {
      return;
    }

    const stream = new EventSource("/api/stream");

    stream.onopen = () => setStatus("live");
    stream.onerror = () => setStatus("reconnecting");
    stream.onmessage = (event) => {
      const frame = JSON.parse(event.data) as Frame;
      if (current.current?.append(frame)) {
        setRevision((n) => n + 1);
      }
    };

    return () => stream.close();
  }, [tier, timeline]);

  const signOut = useCallback(() => {
    logout()
      .then(onSignedOut)
      .catch((cause: Error) => setError(cause.message));
  }, [onSignedOut]);

  if (error) {
    return <p class="error">{error}</p>;
  }

  if (!timeline) {
    return <p class="muted">Loading…</p>;
  }

  return (
    <>
      <header class="bar">
        <h1>pistat</h1>
        <div class="controls">
          <TierPicker value={tier} onChange={setTier} />
          {tier === "live" && <StatusDot status={status} />}
          <button class="link" onClick={signOut}>
            Sign out
          </button>
        </div>
      </header>

      <Tiles timeline={timeline} revision={revision} />
      <Charts timeline={timeline} revision={revision} />
    </>
  );
}

function TierPicker({
  value,
  onChange,
}: {
  value: Tier;
  onChange: (tier: Tier) => void;
}) {
  return (
    <div class="tier">
      {(["live", "history"] as Tier[]).map((tier) => (
        <button
          key={tier}
          class={tier === value ? "active" : ""}
          onClick={() => onChange(tier)}
        >
          {tier === "live" ? "5 min" : "6 h"}
        </button>
      ))}
    </div>
  );
}

function StatusDot({ status }: { status: Status }) {
  return (
    <span class={`status ${status}`} title={status}>
      {status === "live" ? "streaming" : status}
    </span>
  );
}

function Tiles({
  timeline,
  revision,
}: {
  timeline: Timeline;
  revision: number;
}) {
  const tiles = useMemo(
    () =>
      [
        { key: "cpu.total", label: "CPU" },
        { key: "mem.used", label: "RAM used" },
        { key: "mem.available", label: "RAM available" },
        { key: "temp.cpu", label: "Temperature" },
      ].filter((tile) => timeline.columnOf(tile.key) !== undefined),
    [timeline],
  );

  return (
    <section class="tiles" data-revision={revision}>
      {tiles.map((tile) => {
        const unit =
          timeline.meta.find((series) => series.key === tile.key)?.unit ??
          "percent";
        return (
          <div class="tile" key={tile.key}>
            <span class="tile-label">{tile.label}</span>
            <span class="tile-value">
              {formatValue(timeline.latest(tile.key), unit)}
            </span>
          </div>
        );
      })}
    </section>
  );
}

function Charts({
  timeline,
  revision,
}: {
  timeline: Timeline;
  revision: number;
}) {
  const cpuSeries: ChartSeries[] = useMemo(() => {
    const cores = timeline
      .keysMatching("cpu.")
      .filter((series) => series.key !== "cpu.total");

    return [
      { key: "cpu.total", label: "Total", colour: "#ffffff", width: 2 },
      ...cores.map((series, i) => ({
        key: series.key,
        label: series.label,
        colour: CORE_COLOURS[i % CORE_COLOURS.length],
      })),
    ];
  }, [timeline]);

  const memorySeries: ChartSeries[] = useMemo(
    () => [
      { key: "mem.used", label: "Used", colour: "#7aa2f7", width: 2 },
      { key: "mem.cached", label: "Cached", colour: "#565f89" },
    ],
    [timeline],
  );

  const temperatureSeries: ChartSeries[] = useMemo(
    () => [{ key: "temp.cpu", label: "SoC", colour: "#e0af68", width: 2 }],
    [timeline],
  );

  const data = useCallback(
    (series: ChartSeries[]) => timeline.chartData(series.map((s) => s.key)),
    // revision is the signal that the mutable timeline changed.
    [timeline, revision],
  );

  return (
    <section class="charts">
      <Chart
        title="CPU"
        unit="percent"
        range={[0, 100]}
        series={cpuSeries}
        data={data(cpuSeries)}
      />
      <Chart
        title="Memory"
        unit="bytes"
        series={memorySeries}
        data={data(memorySeries)}
      />
      <Chart
        title="Temperature"
        unit="celsius"
        series={temperatureSeries}
        data={data(temperatureSeries)}
      />
    </section>
  );
}
