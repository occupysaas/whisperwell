<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import { picture } from './pictures'

// Shows a picture of a message large. The preview stands there until the picture has loaded.
const { t } = useI18n()
const open = computed({ get: () => !!picture.value, set: (value) => { if (!value) picture.value = undefined } })
const failed = ref(false)
watch(picture, () => (failed.value = false))
const download = computed(() => picture.value?.address.replace('/user_uploads/', '/user_uploads/download/'))
</script>

<template>
  <AppDialog v-model:open="open" :title="picture?.name ?? ''" large>
    <template #title><bdi class="wrap-anywhere normal-case tracking-normal">{{ picture?.name }}</bdi></template>
    <div v-if="picture" class="grid h-full min-h-40 place-items-center">
      <img :key="picture.address" :src="failed ? picture.preview : picture.address" :alt="picture.name" :width="picture.width" :height="picture.height"
        class="h-auto max-h-full w-auto max-w-full bg-contain bg-center bg-no-repeat object-contain" :style="{ backgroundImage: failed ? undefined : `url(${JSON.stringify(picture.preview)})` }"
        @load="($event.target as HTMLElement).style.backgroundImage = 'none'" @error="failed = true">
    </div>
    <template #footer="{ close }">
      <AppButton :href="download">{{ t('picture.download') }}</AppButton>
      <AppButton @click="close">{{ t('action.close') }}</AppButton>
    </template>
  </AppDialog>
</template>
