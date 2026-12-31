import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useLiveStore } from '../live/live'

/** Dates in the chosen language, where the reader is. */
export function useDates() {
  const { locale } = useI18n()
  const live = useLiveStore()
  /** Without the setting, the language decides. */
  const hours = computed(() => (live.settings.twenty_four_hour_time === true ? { hourCycle: 'h23' } as const : {}))
  const day = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium' }))
  const time = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short', ...hours.value }))
  const clock = computed(() => new Intl.DateTimeFormat(locale.value, { timeStyle: 'short', ...hours.value }))
  const near = computed(() => new Intl.RelativeTimeFormat(locale.value, { numeric: 'auto' }))
  const long = computed(() => new Intl.DateTimeFormat(locale.value, { weekday: 'long', day: 'numeric', month: 'long' }))
  const longYear = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'long' }))
  /** Today, yesterday, or a date with its weekday or year. From seconds. */
  function formatDate(seconds: number, now = new Date()) {
    const date = new Date(seconds * 1000)
    const days = Math.round((new Date(date).setHours(0, 0, 0, 0) - new Date(now).setHours(0, 0, 0, 0)) / 86_400_000)
    if (days === 0 || days === -1) {
      const word = near.value.format(days, 'day')
      return word.charAt(0).toLocaleUpperCase(locale.value) + word.slice(1)
    }
    return (date.getFullYear() === now.getFullYear() ? long : longYear).value.format(date)
  }
  return {
    formatDate,
    formatClock: (text: string) => clock.value.format(new Date(text)),
    formatDay: (text: string) => day.value.format(new Date(text)),
    formatTime: (text: string) => time.value.format(new Date(text)),
  }
}
