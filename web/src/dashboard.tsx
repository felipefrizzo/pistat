import { useCallback, useEffect, useMemo, useRef, useState } from "preact/hooks";

import {
  fetchProcesses,
  fetchSnapshot,
  logout,
  type Frame,
  type ProcessSnapshot,
  type Tier,
} from "./api";
import { Chart, type ChartSeries } from "./chart";
import { formatBytes, formatValue } from "./format";
import { Timeline } from "./timeline";

/** Retained points per tier, matching the server's ring buffer. */
const CAPACITY: Record<Tier, number> = { live: 300, history: 2160 };

const CORE_COLOURS = ["#7aa2f7", "#9ece6a", "#e0af68", "#bb9af7", "#f7768e", "#7dcfff"];
const NET_COLOURS = ["#7aa2f7", "#bb9af7", "#7dcfff", "#9ece6a"];

type Status = "connecting" | "live" | "reconnecting";

interface DashboardProps {
  onSignedOut: () => void;
}

export function Dashboard({ onSignedOut }: DashboardProps) {
  const [tier, setTier] = useState<Tier>("live");
  const [timeline, setTimeline] = useState<Timeline | null>(null);
  const [status, setStatus] = useState<Status>("connecting");
  const [error, setError] = useState<string | null>(null);
  const [processes, setProcesses] = useState<ProcessSnapshot | null>(null);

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

  useEffect(() => {
    let cancelled = false;

    const load = () => {
      fetchProcesses()
        .then((snap) => !cancelled && setProcesses(snap))
        .catch(() => undefined);
    };

    load();
    const id = window.setInterval(load, 5000);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, []);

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
      {processes && <ProcessTables snapshot={processes} />}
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
        { key: "cpu.freq", label: "Frequency" },
        { key: "host.uptime", label: "Uptime" },
        { key: "throttle.undervoltage", label: "Undervoltage" },
        { key: "throttle.undervoltage_sticky", label: "UV since start" },
        { key: "self.cpu", label: "pistat CPU" },
        { key: "self.rss", label: "pistat RSS" },
        { key: "fs.root.used", label: "Root used" },
      ].filter((tile) => timeline.columnOf(tile.key) !== undefined),
    [timeline],
  );

  return (
    <section class="tiles" data-revision={revision}>
      {tiles.map((tile) => {
        const unit =
          timeline.meta.find((series) => series.key === tile.key)?.unit ??
          "percent";
        const warn =
          tile.key.startsWith("throttle.") && timeline.latest(tile.key) === 1;
        return (
          <div class={`tile${warn ? " warn" : ""}`} key={tile.key}>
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
      .filter((series) => series.key !== "cpu.total" && series.key !== "cpu.freq");

    return [
      { key: "cpu.total", label: "Total", colour: "#ffffff", width: 2 },
      ...cores.map((series, i) => ({
        key: series.key,
        label: series.label,
        colour: CORE_COLOURS[i % CORE_COLOURS.length]!,
      })),
    ];
  }, [timeline]);

  const memorySeries: ChartSeries[] = useMemo(
    () =>
      [
        { key: "mem.used", label: "Used", colour: "#7aa2f7", width: 2 },
        { key: "mem.cached", label: "Cached", colour: "#565f89" },
        { key: "self.rss", label: "pistat", colour: "#bb9af7" },
      ].filter((series) => timeline.columnOf(series.key) !== undefined),
    [timeline],
  );

  const temperatureSeries: ChartSeries[] = useMemo(
    () => [{ key: "temp.cpu", label: "SoC", colour: "#e0af68", width: 2 }],
    [timeline],
  );

  const diskSeries: ChartSeries[] = useMemo(
    () =>
      [
        { key: "disk.read_bps", label: "Read", colour: "#9ece6a", width: 2 },
        { key: "disk.write_bps", label: "Write", colour: "#f7768e", width: 2 },
      ].filter((series) => timeline.columnOf(series.key) !== undefined),
    [timeline],
  );

  const networkSeries: ChartSeries[] = useMemo(
    () =>
      timeline.keysMatching("net.").map((series, i) => ({
        key: series.key,
        label: series.label,
        colour: NET_COLOURS[i % NET_COLOURS.length]!,
        width: 1.5,
      })),
    [timeline],
  );

  const data = useCallback(
    (series: ChartSeries[]) => timeline.chartData(series.map((s) => s.key)),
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
      {diskSeries.length > 0 && (
        <Chart
          title="Disk I/O"
          unit="bps"
          series={diskSeries}
          data={data(diskSeries)}
        />
      )}
      {networkSeries.length > 0 && (
        <Chart
          title="Network"
          unit="bps"
          series={networkSeries}
          data={data(networkSeries)}
        />
      )}
    </section>
  );
}

function ProcessTables({ snapshot }: { snapshot: ProcessSnapshot }) {
  return (
    <section class="processes">
      <ProcessTable title="Top CPU" rows={snapshot.by_cpu} />
      <ProcessTable title="Top RSS" rows={snapshot.by_rss} />
    </section>
  );
}

function ProcessTable({
  title,
  rows,
}: {
  title: string;
  rows: ProcessSnapshot["by_cpu"];
}) {
  return (
    <div class="process-panel">
      <h2>{title}</h2>
      <table>
        <thead>
          <tr>
            <th>PID</th>
            <th>Command</th>
            <th>CPU</th>
            <th>RSS</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={`${title}-${row.pid}`}>
              <td>{row.pid}</td>
              <td class="comm">{row.comm}</td>
              <td>{row.cpu_percent.toFixed(1)}%</td>
              <td>{formatBytes(row.rss_bytes)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
