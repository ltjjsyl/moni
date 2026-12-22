import React from 'react';
import type { TrendPoint } from '../types/api';

interface SparklineProps {
  points: TrendPoint[];
  field: 'cpu_percent' | 'mem_percent';
  color: string;
  label: string;
  height?: number;
}

export const Sparkline: React.FC<SparklineProps> = ({
  points,
  field,
  color,
  label,
  height = 28,
}) => {
  const width = 140;
  const pad = 2;

  if (!points || points.length < 2) {
    return (
      <div className="flex flex-col gap-0.5">
        <div className="flex items-center justify-between text-[10px] text-[var(--text-muted)]">
          <span>{label}</span>
          <span className="tabular-nums">--</span>
        </div>
        <div
          className="w-full rounded bg-[var(--bg-well)] flex items-center justify-center text-[10px] text-[var(--text-muted)]"
          style={{ height }}
        >
          ...
        </div>
      </div>
    );
  }

  const vals = points.map((p) => Math.max(0, Math.min(100, Number(p[field]) || 0)));
  const last = vals[vals.length - 1];
  const stepX = (width - pad * 2) / Math.max(1, vals.length - 1);

  const coords = vals.map((v, idx) => {
    const x = pad + idx * stepX;
    const y = height - pad - (v / 100) * (height - pad * 2);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });

  const polyline = coords.join(' ');
  const area = `${pad},${height - pad} ${polyline} ${(width - pad).toFixed(1)},${height - pad}`;
  const gradId = `grad-${field}-${color.replace(/[^a-zA-Z0-9]/g, '')}`;

  return (
    <div className="flex flex-col gap-0.5 min-w-0">
      <div className="flex items-center justify-between text-[10px] text-[var(--text-secondary)]">
        <span>{label}</span>
        <span className="tabular-nums font-medium">{last.toFixed(1)}%</span>
      </div>
      <svg
        viewBox={`0 0 ${width} ${height}`}
        className="w-full overflow-visible rounded bg-[var(--bg-well)]"
        style={{ height }}
        aria-label={`${label} trend`}
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity="0.28" />
            <stop offset="100%" stopColor={color} stopOpacity="0.02" />
          </linearGradient>
        </defs>
        <polygon points={area} fill={`url(#${gradId})`} />
        <polyline
          fill="none"
          stroke={color}
          strokeWidth="1.6"
          strokeLinejoin="round"
          strokeLinecap="round"
          points={polyline}
        />
      </svg>
    </div>
  );
};
