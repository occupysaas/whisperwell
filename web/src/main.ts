import { createPinia } from 'pinia'
import { createApp } from 'vue'
import App from './App.vue'
import { i18n } from './i18n'
import { router } from './router'
import { useLocaleStore } from './stores/locale'
import './style.css'

declare const __LOAD_ERROR__: string

const pinia = createPinia()
useLocaleStore(pinia).start().then(() => {
  createApp(App).use(pinia).use(i18n).use(router).mount('#app')
}, () => {
  document.documentElement.lang = 'en'
  document.documentElement.dir = 'ltr'
  const root = document.getElementById('app')!
  root.setAttribute('role', 'alert')
  root.textContent = __LOAD_ERROR__
})
