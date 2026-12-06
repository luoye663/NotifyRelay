<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from "vue";
import { LineChart } from "echarts/charts";
import {
  GridComponent,
  LegendComponent,
  TooltipComponent,
} from "echarts/components";
import { init, use, type ECharts, type EChartsCoreOption } from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import type { RuntimeMetricSample } from "../../api/management";
import { useTheme } from "../../composables/useTheme";

use([
  LineChart,
  GridComponent,
  LegendComponent,
  TooltipComponent,
  CanvasRenderer,
]);

const props = defineProps<{ samples: RuntimeMetricSample[] }>();
const { resolvedTheme } = useTheme();
const element = ref<globalThis.HTMLDivElement>();
let chart: ECharts | undefined;
let observer: globalThis.ResizeObserver | undefined;
let resizeFrame = 0;

function seriesData() {
  const rss: Array<[string, number]> = [];
  const heap: Array<[string, number]> = [];
  const gc: Array<[string, number]> = [];
  for (const sample of props.samples) {
    rss.push([
      sample.sampled_at,
      Number((sample.memory_rss_bytes / 1024 / 1024).toFixed(2)),
    ]);
    heap.push([
      sample.sampled_at,
      Number((sample.memory_heap_bytes / 1024 / 1024).toFixed(2)),
    ]);
    gc.push([
      sample.sampled_at,
      Number((sample.gc_pause_ns / 1_000_000).toFixed(3)),
    ]);
  }
  return [
    {
      name: "RSS 内存 (MiB)",
      type: "line",
      showSymbol: false,
      connectNulls: true,
      lineStyle: { width: 2, color: "#2e7a61" },
      itemStyle: { color: "#2e7a61" },
      data: rss,
    },
    {
      name: "Go 堆 (MiB)",
      type: "line",
      showSymbol: false,
      connectNulls: true,
      lineStyle: { width: 2, color: "#3974a8" },
      itemStyle: { color: "#3974a8" },
      data: heap,
    },
    {
      name: "GC 暂停 (ms)",
      type: "line",
      yAxisIndex: 1,
      showSymbol: false,
      connectNulls: true,
      lineStyle: { width: 2, color: "#b46a32" },
      itemStyle: { color: "#b46a32" },
      data: gc,
    },
  ];
}

function baseOption(): EChartsCoreOption {
  const dark = resolvedTheme.value === "dark";
  const textColor = dark ? "#9fb0a7" : "#68766f";
  const legendColor = dark ? "#c8d5ce" : "#526159";
  const axisLineColor = dark ? "#314039" : "#b9c7c0";
  const splitLineColor = dark ? "#23302a" : "#e6ece9";
  return {
    animationDuration: 250,
    grid: { top: 62, right: 46, bottom: 28, left: 50 },
    legend: {
      top: 8,
      left: 0,
      itemWidth: 18,
      itemHeight: 2,
      textStyle: { color: legendColor, fontSize: 12 },
    },
    tooltip: {
      trigger: "axis",
      backgroundColor: dark ? "#1c2621" : "#ffffff",
      borderColor: dark ? "#34443c" : "#d8dfda",
      textStyle: { color: dark ? "#e7efea" : "#17201c" },
    },
    xAxis: {
      type: "time",
      axisLine: { lineStyle: { color: axisLineColor } },
      axisLabel: { color: textColor, hideOverlap: true },
      splitLine: { show: false },
    },
    yAxis: [
      {
        type: "value",
        min: 0,
        axisLabel: { color: textColor },
        splitLine: { lineStyle: { color: splitLineColor } },
      },
      {
        type: "value",
        min: 0,
        axisLabel: { color: textColor },
        splitLine: { show: false },
      },
    ],
    series: seriesData(),
  };
}

function updateSeries() {
  chart?.setOption({ series: seriesData() });
}

function scheduleResize() {
  if (resizeFrame) return;
  if (typeof globalThis.requestAnimationFrame === "function") {
    resizeFrame = globalThis.requestAnimationFrame(() => {
      resizeFrame = 0;
      chart?.resize();
    });
  } else {
    chart?.resize();
  }
}

onMounted(() => {
  if (!element.value) return;
  chart = init(element.value);
  chart.setOption(baseOption());
  observer = new globalThis.ResizeObserver(scheduleResize);
  observer.observe(element.value);
});
watch(() => props.samples, updateSeries);
watch(resolvedTheme, () => {
  chart?.setOption(baseOption());
});
onBeforeUnmount(() => {
  if (resizeFrame && typeof globalThis.cancelAnimationFrame === "function") {
    globalThis.cancelAnimationFrame(resizeFrame);
    resizeFrame = 0;
  }
  observer?.disconnect();
  chart?.dispose();
});
</script>

<template>
  <div
    ref="element"
    class="runtime-chart-canvas"
    role="img"
    aria-label="内存占用和 GC 暂停时间折线图"
  ></div>
</template>
