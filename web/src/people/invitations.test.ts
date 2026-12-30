import { expect, it } from 'vitest'
import { ZulipError } from '../api/zulip'
import { problemOf } from './invitations'

const refused = (data: object) => problemOf(new ZulipError(400, { code: 'INVITATION_FAILED', errors: [], ...data }))

it('says what was wrong with an invitation', () => {
  expect(refused({ daily_limit_reached: true }).key).toBe('invitations.limit')
  expect(refused({}).key).toBe('invitations.addressesHint')
  expect(refused({ errors: [['bad', 'Invalid address.', false], ['mei@example.com', 'Already has an account.', false]] })).toEqual({ key: 'invitations.wrong', addresses: '\u2068bad\u2069', field: true })
  expect(refused({ errors: [['kim@example.com', 'Was invited less than 5 minutes ago.', false]] }).key).toBe('invitations.recent')
  expect(refused({ errors: [['mei@example.com', 'Already has an account.', false]] }).key).toBe('invitations.skipped')
  expect(problemOf(new ZulipError(400, { code: 'BAD_REQUEST' })).key).toBe('invitations.refused')
  expect(problemOf(new Error()).key).toBe('error.connection')
})
