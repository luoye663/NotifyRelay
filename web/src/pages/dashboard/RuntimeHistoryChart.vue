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

use([
  LineChart,
  GridComponent,
  LegendComponent,
  TooltipComponent,
  CanvasRenderer,
]);

const props = defineProps<{ samples: RuntimeMetricSample[] }>();
const element = ref<globalThis.HTMLDivElement>();
let chart: ECharts | undefined;
let observer: globalThis.ResizeObserver | undefined;

function option(): EChartsCoreOption {
  return {
    animationDuration: 250,
    grid: { top: 62, right: 46, bottom: 28, left: 50 },
    legend: {
      top: 8,
      left: 0,
      itemWidth: 18,
      itemHeight: 2,
      textStyle: { color: "#526159", fontSize: 12 },
    },
    tooltip: {
      trigger: "axis",
    },
    xAxis: {
      type: "time",
      axisLine: { lineStyle: { color: "#b9c7c0" } },
      axisLabel: { color: "#68766f", hideOverlap: true },
      splitLine: { show: false },
    },
    yAxis: [
      {
        type: "value",
        min: 0,
        axisLabel: { color: "#68766f" },
        splitLine: { lineStyle: { color: "#e6ece9" } },
      },
      {
        type: "value",
        min: 0,
        axisLabel: { color: "#68766f" },
        splitLine: { show: false },
      },
    ],
    series: [
      {
        name: "RSS 内存 (MiB)",
        type: "line",
        showSymbol: false,
        connectNulls: true,
        lineStyle: { width: 2, color: "#2e7a61" },
        itemStyle: { color: "#2e7a61" },
        data: props.samples.map((sample) => [
          sample.sampled_at,
          Number((sample.memory_rss_bytes / 1024 / 1024).toFixed(2)),
        ]),
      },
      {
        name: "Go 堆 (MiB)",
        type: "line",
        showSymbol: false,
        connectNulls: true,
        lineStyle: { width: 2, color: "#3974a8" },
        itemStyle: { color: "#3974a8" },
        data: props.samples.map((sample) => [
          sample.sampled_at,
          Number((sample.memory_heap_bytes / 1024 / 1024).toFixed(2)),
        ]),
      },
      {
        name: "GC 暂停 (ms)",
        type: "line",
        yAxisIndex: 1,
        showSymbol: false,
        connectNulls: true,
        lineStyle: { width: 2, color: "#b46a32" },
        itemStyle: { color: "#b46a32" },
        data: props.samples.map((sample) => [
          sample.sampled_at,
          Number((sample.gc_pause_ns / 1_000_000).toFixed(3)),
        ]),
      },
    ],
  };
}

function render() {
  chart?.setOption(option(), true);
}

onMounted(() => {
  if (!element.value) return;
  chart = init(element.value);
  render();
  observer = new globalThis.ResizeObserver(() => chart?.resize());
  observer.observe(element.value);
});
watch(() => props.samples, render);
onBeforeUnmount(() => {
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
