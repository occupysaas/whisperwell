import { expect, test } from 'vitest'
import { shortName, webhookAddress } from './bots'

test('makes a short name from any name', () => {
  expect(shortName('Build Server')).toBe('build-server')
  expect(shortName(' Übersicht (täglich) ')).toBe('ubersicht-taglich')
  expect(shortName('ビルド')).toBe('bot')
  expect(shortName('a'.repeat(29) + ' b')).toBe('a'.repeat(29))
})

test('writes the address of a webhook', () => {
  expect(webhookAddress('https://chat.example.com', 'github', 'KEY', '5', ' R&D ')).toBe('https://chat.example.com/api/v1/external/github?api_key=KEY&stream=5&topic=R%26D')
  expect(webhookAddress('https://chat.example.com', 'slack_incoming', 'KEY', '', 'x')).toBe('https://chat.example.com/api/v1/external/slack_incoming?api_key=KEY')
})
