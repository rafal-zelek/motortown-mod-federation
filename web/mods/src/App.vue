<script setup lang="ts">
import ModsLayer from "./ModsLayer.vue";
import ModsScreen from "./ModsScreen.vue";
import type { ModsStore } from "./store";
defineProps<{ store: ModsStore }>();
</script>
<template>
  <ModsScreen :store="store" />
  <ModsLayer :store="store" />
</template>
