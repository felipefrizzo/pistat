import { useEffect, useRef } from "preact/hooks";
import uPlot from "uplot";

import type { Reading, Unit } from "./api";
import { formatValue } from "./format";

export interface ChartSeries {
  key: string;
  label: string;
  colour: string;
  width?: number;
}

interface ChartProps {
  title: string;
  unit: Unit;
  series: ChartSeries[];
  data: (number[] | Reading[])[];

  /** Fixed y range, for units with meaningful bounds such as percentages. */
  range?: [number, number];
}

const HEIGHT = 180;

/**
 * Chart wraps uPlot, which owns its own DOM. The instance is created once and
 * then fed with setData; recreating it on every sample would drop the
 * cursor and cost far more than the redraw.
 */
export function Chart({ title, unit, series, data, range }: ChartProps) {
  const container = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const latest = useRef(data);

  latest.current = data;

  useEffect(() => {
    if (!container.current) {
      return;
    }

    const options: uPlot.Options = {
      title,
      width: container.current.clientWidth,
      height: HEIGHT,
      cursor: { drag: { x: true, y: false } },
      legend: { live: true },
      scales: { y: range ? { range } : {} },
      axes: [
        {},
        {
          values: (_, ticks) => ticks.map((tick) => formatValue(tick, unit)),
        },
      ],
      series: [
        {},
        ...series.map((entry) => ({
          label: entry.label,
          stroke: entry.colour,
          width: entry.width ?? 1.5,
          value: (_: uPlot, value: number | null) => formatValue(value, unit),
        })),
      ],
    };

    plot.current = new uPlot(
      options,
      latest.current as uPlot.AlignedData,
      container.current,
    );

    const resize = () => {
      if (container.current && plot.current) {
        plot.current.setSize({
          width: container.current.clientWidth,
          height: HEIGHT,
        });
      }
    };

    window.addEventListener("resize", resize);

    return () => {
      window.removeEventListener("resize", resize);
      plot.current?.destroy();
      plot.current = null;
    };
    // The series layout is fixed for the lifetime of a mounted chart; only the
    // data changes, and that is handled by the effect below.
  }, [title, unit]);

  useEffect(() => {
    plot.current?.setData(data as uPlot.AlignedData);
  }, [data]);

  return <div class="chart" ref={container} />;
}
