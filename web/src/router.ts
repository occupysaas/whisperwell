import { createRouter, createWebHistory } from 'vue-router'
import HomePage from './pages/HomePage.vue'
import NotFoundPage from './pages/NotFoundPage.vue'
import SignInPage from './pages/SignInPage.vue'
import MessageView from './messages/MessageView.vue'
import { fromZulip } from './messages/addresses'
import PasswordForm from './people/PasswordForm.vue'
import { useSessionStore } from './stores/session'

declare module 'vue-router' {
  interface RouteMeta {
    /** Message key of the page's name, for its heading and the browser tab. */
    title: string
    /** Can be opened without signing in. */
    public?: boolean
    /** Opens this large dialog over the page. App.vue shows it. */
    dialog?: 'account' | 'administration' | 'channels'
    /** Fills the window and scrolls inside. It names the tab itself. */
    fills?: boolean
  }
}

/** The tabs of the administration dialog, as they are in its address. */
export const adminTabs = ['people', 'invitations', 'groups', 'permissions', 'profiles', 'bots', 'messages', 'sign-in', 'email', 'export', 'history'] as const

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', meta: { title: 'nav.inbox' }, component: HomePage },
    { path: '/channels/:id([0-9]+)?', meta: { title: 'nav.channels', dialog: 'channels' }, component: HomePage },
    { path: '/account', meta: { title: 'account.title', dialog: 'account' }, component: HomePage },
    { path: `/administration/:tab(${adminTabs.join('|')})?`, meta: { title: 'admin.title', dialog: 'administration' }, component: HomePage },
    { path: '/channel/:channel', name: 'channel', meta: { title: 'messages.title', fills: true }, component: MessageView },
    { path: '/direct/:people', name: 'direct', meta: { title: 'messages.title', fills: true }, component: MessageView },
    { path: '/search', meta: { title: 'search.title' }, component: () => import('./search/SearchPage.vue') },
    { path: '/scheduled', meta: { title: 'schedule.title' }, component: () => import('./scheduled/ScheduledPage.vue') },
    { path: '/forgotten-password', meta: { title: 'signIn.forgotten', public: true }, component: () => import('./pages/ForgottenPasswordPage.vue') },
    { path: '/join', meta: { title: 'join.title', public: true }, component: () => import('./pages/JoinPage.vue') },
    { path: '/email/stop/:token', meta: { title: 'email.stop', public: true }, component: () => import('./pages/StopEmailsPage.vue') },
    { path: '/password', meta: { title: 'password.set', public: true }, component: PasswordForm, props: { reset: true } },
    { path: '/sign-in', meta: { title: 'signIn.title', public: true }, component: SignInPage },
    { path: '/:path(.*)*', meta: { title: 'notFound.title' }, component: NotFoundPage },
  ],
  // Choosing something on a page, such as a view, doesn't move it.
  scrollBehavior: (to, from, saved) => saved ?? (to.path === from.path ? false : { top: 0 }),
})

/** The page to open after signing in: the `to` in the address, if it is one of ours. */
export const afterSignIn = (to: unknown) => (typeof to === 'string' && /^\/(?![/\\])/.test(to) ? to : '/')

// This only decides what to show. The server checks every request itself.
router.beforeEach(async (to, from) => {
  // Links of Zulip have everything after the #.
  if (to.path === '/' && to.hash.startsWith('#narrow/')) return fromZulip(to.hash) ?? '/not-found'
  const session = useSessionStore()
  if (session.status === 'unknown') await session.load()
  if (to.meta.dialog === 'administration' && session.status === 'signedIn' && !session.administrator) return '/'
  if (session.status === 'signedOut' && !to.meta.public) return { path: '/sign-in', query: to.fullPath === '/' ? {} : { to: to.fullPath } }
  // Someone who is signed in may try another account, from an invitation, and has
  // to see what went wrong. The page takes the error out of its address.
  const failed = to.query.error !== undefined || from.path === '/sign-in'
  if (session.status === 'signedIn' && to.path === '/sign-in' && !failed) return afterSignIn(to.query.to)
})
