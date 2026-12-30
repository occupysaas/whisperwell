import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

/** Dates in the chosen language, where the reader is. */
export function useDates() {
  const { locale } = useI18n()
  const day = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium' }))
  const time = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }))
  return {
    formatDay: (text: string) => day.value.format(new Date(text)),
    formatTime: (text: string) => time.value.format(new Date(text)),
  }
}
