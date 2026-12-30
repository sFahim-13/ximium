import { computed, effect, signal } from '@preact/signals'
import { settings } from './store'

const asks = window.matchMedia('(prefers-color-scheme: dark)')
const system = signal(asks.matches)
asks.addEventListener('change', (e) => (system.value = e.matches))

export const dark = computed(() => (settings.value.theme === 'system' ? system.value : settings.value.theme === 'dark'))

effect(() => {
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
})
