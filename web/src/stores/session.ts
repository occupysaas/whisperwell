import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import { api, type Schemas } from '../api/client'
import { personHeader, sendFor } from '../api/person'
import { roles } from '../people/roles'
import { forgetDrafts, sendLast } from '../writing/drafts'
import { useLocaleStore } from './locale'

const PATH = '/whisperwell/1/session'

// Failed provider sign-ins return with just the error code.
const returnKey = 'whisperwell.oidcReturn'
export function rememberOidcReturn(path: string) {
  try {
    sessionStorage.setItem(returnKey, path)
  } catch {
    // A successful sign-in still returns to the requested page.
  }
}

export function takeOidcReturn() {
  try {
    const path = sessionStorage.getItem(returnKey)
    sessionStorage.removeItem(returnKey)
    return path
  } catch {
    return null // storage can be blocked
  }
}

/** Who is signed in. The router loads it before the first page. */
export const useSessionStore = defineStore('session', () => {
  const status = ref<'unknown' | 'signedOut' | 'signedIn' | 'failed'>('unknown')
  const user = ref<Schemas['User']>()
  /** Only decides what to show. The server checks every request itself. */
  const administrator = ref(false)
  const owner = ref(false)
  /** Whether this server can send email. */
  const email = ref(false)
  const locale = useLocaleStore()

  function set(session: Schemas['Session']) {
    status.value = session.signedIn ? 'signedIn' : 'signedOut'
    if (session.signedIn) takeOidcReturn()
    user.value = session.user
    administrator.value = session.administrator
    owner.value = session.role === roles.owner
    email.value = !!session.email
    if (session.language === '') void saveLanguage()
  }

  /** While the page is open. */
  function changeRole(role: number) {
    administrator.value = role <= roles.administrator
    owner.value = role === roles.owner
  }

  // Emails use the language that someone chose last, or else the first browser's.
  async function saveLanguage() {
    if (status.value !== 'signedIn') return
    try {
      await api.PUT('/whisperwell/1/language', { body: locale.locale })
    } catch {
      // The next visit tries again if none is saved.
    }
  }
  watch(() => locale.locale, saveLanguage)

  // The session can end while a page is open. Any refused request shows that.
  api.use({
    onRequest({ request, schemaPath }) {
      // Asking who is signed in, and signing in, are for anyone.
      if (schemaPath !== PATH || request.method === 'DELETE') for (const [name, value] of Object.entries(personHeader())) request.headers.set(name, value)
    },
    onResponse({ response, schemaPath }) {
      if (response.status === 401 && schemaPath !== PATH) void load() // someone else can be signed in now
    },
  })

  watch(user, (now) => sendFor(now?.userId), { flush: 'sync' })

  async function load() {
    try {
      const { data } = await api.GET(PATH)
      if (data?.user && user.value && data.user.userId !== user.value.userId) {
        // Nothing of the person before may stay on the screen or in memory.
        location.reload()
      } else if (data) set(data)
      else status.value = 'failed'
    } catch {
      status.value = 'failed'
    }
  }

  async function signIn(email: string, password: string): Promise<'done' | 'wrong' | 'limited' | 'failed'> {
    try {
      const { data, response } = await api.POST(PATH, { body: { email, password } })
      if (data) set(data)
      return data ? 'done' : response.status === 401 ? 'wrong' : response.status === 429 ? 'limited' : 'failed'
    } catch {
      return 'failed'
    }
  }

  /** Says whether it worked, so nobody walks away from an open session. With `url`,
   * the browser should go there to sign out at the provider too. */
  async function signOut(): Promise<{ done: boolean; url?: string }> {
    try {
      await sendLast()
      const { data, response } = await api.DELETE(PATH)
      const person = user.value?.userId
      if (response.status === 401 && person) {
        // They are signed out already, and someone else is signed in.
        forgetDrafts(person)
        await load()
        return { done: true }
      }
      if (response.ok) set({ signedIn: false, administrator: false })
      if (response.ok && person) forgetDrafts(person)
      return { done: response.ok, url: data?.url }
    } catch {
      return { done: false }
    }
  }

  return { status, user, administrator, owner, email, changeRole, load, signIn, signOut }
})
