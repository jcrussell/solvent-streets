// Augments Chart.js's types with the dashboard's own plugin
// (app.js verticalCrosshairPlugin): a chart opts out with
// plugins.verticalCrosshair = false. A module file, so this augments the
// package's types rather than replacing them.
import type { ChartType, DefaultDataPoint } from 'chart.js';

declare module 'chart.js' {
  interface PluginOptionsByType<TType extends ChartType> {
    verticalCrosshair?: false;
  }
  // The plugin's per-chart state, which its afterInit puts on every chart:
  // the hovered and pinned x pixel and the pinned index, null when there is
  // none.
  interface Chart<TType extends ChartType = ChartType, TData = DefaultDataPoint<TType>, TLabel = unknown> {
    $crosshair: { x: number | null; pinnedX: number | null; pinnedIndex: number | null | undefined };
  }
}
