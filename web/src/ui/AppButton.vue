<script setup lang="ts">
// primary: the one main action. danger: a main action that destroys something.
// tab: not an action, but opens one of several views. TabList uses it.
// busy: shows that the server is working on it.
withDefaults(defineProps<{ href?: string; variant?: 'primary' | 'secondary' | 'danger' | 'tab'; type?: 'button' | 'submit'; disabled?: boolean; busy?: boolean }>(), {
  variant: 'secondary',
  type: 'button',
})
const colors = {
  primary: 'rounded border border-accent bg-accent text-accent-ink enabled:hover:border-accent-hover enabled:hover:bg-accent-hover',
  secondary: 'rounded border border-rule bg-bg text-ink enabled:hover:bg-accent-soft',
  danger: 'rounded border border-accent bg-bg text-accent enabled:hover:bg-accent-soft',
  tab: 'border-b-4 border-transparent text-ink hover:bg-tag aria-pressed:border-selected-rule aria-pressed:bg-selected aria-pressed:text-selected-ink aria-selected:border-selected-rule aria-selected:bg-selected aria-selected:text-selected-ink',
}
const classes = 'inline-flex min-h-11 max-w-full cursor-pointer items-center justify-center gap-2 px-4 font-bold wrap-anywhere disabled:cursor-not-allowed disabled:border-hair disabled:bg-tag disabled:text-muted'
</script>

<template>
  <a v-if="href" data-button :href="href" :class="[classes, colors.secondary]" class="hover:bg-accent-soft"><slot /></a>
  <button v-else :type="type" :disabled="disabled" :aria-busy="busy || undefined" :class="[classes, colors[variant]]">
    <span v-if="busy" class="size-4 shrink-0 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none" aria-hidden="true" /><slot />
  </button>
</template>
