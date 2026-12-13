<script setup lang="ts">
defineProps<{ title: string }>();
</script>

<template>
  <section class="page-scaffold">
    <h2 class="mobile-title-duplicate">{{ title }}</h2>
    <slot />
  </section>
</template>

<style scoped>
.page-scaffold { display: grid; gap: 16px; min-width: 0; }
h2 { margin: 0; }
</style>
