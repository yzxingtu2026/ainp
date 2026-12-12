<template>
  <svg class="wf-edge-markers" width="0" height="0" aria-hidden="true" focusable="false">
    <defs>
      <marker
        id="wf-arrow"
        class="wf-arrow"
        markerWidth="8"
        markerHeight="8"
        refX="7"
        refY="4"
        orient="auto"
        markerUnits="userSpaceOnUse"
      >
        <path d="M0.75,0.75 L7.25,4 L0.75,7.25 Z" />
      </marker>
      <marker
        id="wf-arrow-active"
        class="wf-arrow active"
        markerWidth="8"
        markerHeight="8"
        refX="7"
        refY="4"
        orient="auto"
        markerUnits="userSpaceOnUse"
      >
        <path d="M0.75,0.75 L7.25,4 L0.75,7.25 Z" />
      </marker>
      <marker
        id="wf-arrow-flow"
        class="wf-arrow flow"
        markerWidth="8"
        markerHeight="8"
        refX="7"
        refY="4"
        orient="auto"
        markerUnits="userSpaceOnUse"
      >
        <path d="M0.75,0.75 L7.25,4 L0.75,7.25 Z" />
      </marker>
    </defs>
  </svg>
</template>

<style scoped>
.wf-edge-markers {
  position: absolute;
}
.wf-arrow path {
  fill: var(--wf-handle, #8993a5);
  stroke: var(--wf-handle, #8993a5);
  stroke-width: 1.5;
  stroke-linejoin: round;
}
.wf-arrow.active path {
  fill: var(--workflow-edge-active-color, #4785cf);
  stroke: var(--workflow-edge-active-color, #4785cf);
}
.wf-arrow.flow path {
  fill: rgb(var(--primary-color));
  stroke: rgb(var(--primary-color));
}
</style>
