import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api, ApiError } from '../../src/api/client'
import { useChatStore } from '../../src/stores/chat'
import type { ChatMessage } from '../../src/api/types'

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.restoreAllMocks())

const msg = (id: number, extra: Partial<ChatMessage> = {}): ChatMessage =>
  ({ id, sender_username: 'alice', recipient_username: 'bob', content: 'hi', created_at: '2026-12-17T10:00:00Z', ...extra }) as ChatMessage

it('a message the server refuses stays in the thread as not sent, with the reason', async () => {
  const chat = useChatStore()
  chat.myUsername = 'bob'
  vi.spyOn(api, 'post').mockRejectedValue(new ApiError(429, JSON.stringify({ detail: 'You are sending messages too fast.' })))
  await chat.sendMessage('dm', 'alice', 'hello there')
  const [p] = chat.pendingFor('dm', 'alice')
  expect(p).toMatchObject({ content: 'hello there', status: 'failed' })
  expect(p.error).toContain('too fast')
})

it('retrying a failed message delivers it once and clears it from pending', async () => {
  const chat = useChatStore()
  chat.myUsername = 'bob'
  chat.messagesByTarget['dm:alice'] = []
  const post = vi.spyOn(api, 'post').mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(msg(7, { sender_username: 'bob', recipient_username: 'alice', content: 'hello' }))
  await chat.sendMessage('dm', 'alice', 'hello')
  const id = chat.pendingFor('dm', 'alice')[0].tempId
  await chat.retryPending('dm', 'alice', id)
  expect(post).toHaveBeenCalledTimes(2)
  expect(chat.pendingFor('dm', 'alice')).toHaveLength(0)
  expect(chat.messagesFor('dm', 'alice').map((m) => m.id)).toEqual([7])
  // the live push of the same message afterwards is not shown twice
  expect(chat.addMessage(msg(7, { sender_username: 'bob', recipient_username: 'alice' }))).toBe(false)
})

it('discarding drops a failed message', async () => {
  const chat = useChatStore()
  vi.spyOn(api, 'post').mockRejectedValue(new Error('offline'))
  await chat.sendMessage('group', 'sales', 'x')
  chat.discardPending('group', 'sales', chat.pendingFor('group', 'sales')[0].tempId)
  expect(chat.pendingFor('group', 'sales')).toHaveLength(0)
})

it('a muted thread only counts messages that mention me', () => {
  const chat = useChatStore()
  chat.unread = { 'dm:alice': 3, 'group:sales': 5, 'dm:carol': 2 }
  chat.mentions = { 'group:sales': 1 }
  chat.muted = { 'group:sales': true, 'dm:carol': true }
  expect(chat.visibleUnread).toEqual({ 'dm:alice': 3, 'group:sales': 1 })
  expect(chat.totalUnread).toBe(4)
  expect(chat.hasUnread).toBe(true)
  chat.mentions = {}
  expect(chat.visibleUnread).toEqual({ 'dm:alice': 3 })
})

it('muting is shown at once and undone if the server says no', async () => {
  const chat = useChatStore()
  vi.spyOn(api, 'put').mockRejectedValue(new Error('x'))
  await chat.toggleMute('dm:bob')
  expect(chat.muted['dm:bob']).toBe(false)
  vi.spyOn(api, 'put').mockResolvedValue({})
  await chat.toggleMute('dm:bob')
  expect(chat.muted['dm:bob']).toBe(true)
})

it('reacting puts the server answer into the thread', async () => {
  const chat = useChatStore()
  chat.myUsername = 'bob'
  chat.messagesByTarget['dm:alice'] = [msg(3, { sender_username: 'alice', recipient_username: 'bob' })]
  vi.spyOn(api, 'post').mockResolvedValue(msg(3, { reactions: [{ emoji: '👍', users: ['bob'] }] }))
  await chat.react(chat.messagesByTarget['dm:alice'][0], '👍')
  expect(chat.messagesByTarget['dm:alice'][0].reactions).toEqual([{ emoji: '👍', users: ['bob'] }])
})

it('the newest message id per thread follows what arrives', () => {
  const chat = useChatStore()
  chat.myUsername = 'bob'
  chat.messagesByTarget['dm:alice'] = []
  chat.addMessage(msg(5))
  chat.addMessage(msg(4))
  expect(chat.latest['dm:alice']).toBe(5)
})
