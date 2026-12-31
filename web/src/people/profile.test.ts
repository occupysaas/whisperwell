import { expect, it } from 'vitest'
import { choicesOf, isLink, kinds, leadsTo, wantsLink, type ProfileField } from './profile'

const field = (type: number, data = ''): ProfileField => ({ id: 1, name: 'x', type, hint: '', field_data: data, required: false, editable_by_user: true })
const sites = { github: { text: 'GitHub', name: '', url_pattern: 'https://github.com/%(username)s' }, mastodon: { text: 'Mastodon', name: '', url_pattern: '%(username)s' }, discord: { text: 'Discord', name: '', url_pattern: '' } }
const account = (site: string, more = '') => field(kinds.account, `{"subtype":"${site}"${more}}`)

it('puts choices in their order', () => {
  expect(choicesOf(field(kinds.choice, '{"b":{"text":"Blue","order":"2"},"a":{"text":"Amber","order":"10"},"0":{"text":"Red","order":"1"}}')).map((c) => c.label)).toEqual(['Red', 'Blue', 'Amber'])
  expect(choicesOf(field(kinds.choice, 'broken'))).toEqual([])
})

it('leads only to websites', () => {
  expect(leadsTo(field(kinds.link), 'https://example.com/a', sites)).toBe('https://example.com/a')
  expect(leadsTo(field(kinds.link), 'javascript:alert(1)', sites)).toBeUndefined()
  expect(leadsTo(field(kinds.short), 'https://example.com', sites)).toBeUndefined()
  expect(leadsTo(account('github'), '../$&a?b', sites)).toBe('https://github.com/..%2F%24%26a%3Fb')
  expect(leadsTo(account('mastodon'), 'https://social.example/@mei', sites)).toBe('https://social.example/@mei')
  expect(leadsTo(account('mastodon'), 'javascript:alert(1)', sites)).toBeUndefined()
  expect(leadsTo(account('discord'), 'mei#1', sites)).toBeUndefined()
  expect(leadsTo(account('custom', ',"url_pattern":"https://wiki.example.com/%(username)s"'), 'mei', sites)).toBe('https://wiki.example.com/mei')
  expect(wantsLink(account('mastodon'), sites)).toBe(true)
  expect(wantsLink(account('github'), sites)).toBe(false)
  for (const wrong of ['', 'example.com', 'https:example.com', 'ftp://example.com', 'https://intranet', 'https://example.com/a b', 'https://bank.example@other.example']) expect(isLink(wrong), wrong).toBe(false)
})
