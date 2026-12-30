<script setup lang="ts">
/** The page at the size of a launcher window, on the mock API, in one scenario. */
import { onBeforeUnmount, onMounted, ref } from "vue";
import App from "../App.vue";
import type { Lang } from "../i18n";
import { scenarioMock, type ScenarioName } from "../mock/scenarios";
import { createModsStore } from "../store";

const props = withDefaults(
  defineProps<{
    scenario: ScenarioName;
    lang?: Lang;
    width?: number;
    height?: number;
  }>(),
  { lang: "en", width: 468, height: 655 },
);
const { mock, play } = scenarioMock(props.scenario, { speed: 0.3 });
const store = createModsStore(mock, props.lang, {
  app: "Companion",
  home: "#",
  repositories: ["rafal-zelek/motortown-companion"],
});
const gameRunning = ref(mock.state.game);
onMounted(() => play(store));
onBeforeUnmount(() => store.dispose());
</script>
<template>
  <label>
    <input
      v-model="gameRunning"
      type="checkbox"
      @change="mock.state.game = gameRunning"
    />
    Motor Town is running
  </label>
  <div
    class="mt-window"
    :style="{ width: width + 'px', height: height + 'px' }"
  >
    <div class="mt-scroll">
      <App :store="store" />
    </div>
  </div>
</template>
<style>
body {
  overflow: auto;
}
/* A transform keeps the dialogs inside the pretend window. */
.mt-window {
  position: relative;
  transform: translateZ(0);
  overflow: clip;
  max-width: 100%;
  background: var(--mods-page);
  border: 1px solid var(--mods-border);
}
.mt-scroll {
  height: 100%;
  overflow: auto;
}
</style>
