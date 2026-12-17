import { describe, expect, it } from 'vitest'
import { applyMention, isImageName, mentionQuery, mentionTokens, mentionsUser } from '../../src/utils/chatText'

describe('mentionsUser', () => {
  it('finds @name as its own word, ignoring case', () => {
    expect(mentionsUser('ping @alice please', 'alice')).toBe(true)
    expect(mentionsUser('@Alice.', 'alice')).toBe(true)
    expect(mentionsUser('(@alice)', 'alice')).toBe(true)
  })
  it('ignores emails and longer names', () => {
    expect(mentionsUser('mail alice@example.com', 'alice')).toBe(false)
    expect(mentionsUser('bob@alice.com', 'alice')).toBe(false)
    expect(mentionsUser('@alice-smith', 'alice')).toBe(false)
    expect(mentionsUser('@alices', 'alice')).toBe(false)
  })
  it('treats regex characters in a name literally', () => {
    expect(mentionsUser('hi @a.b', 'a.b')).toBe(true)
    expect(mentionsUser('hi @axb', 'a.b')).toBe(false)
  })
})

describe('mentionTokens', () => {
  it('marks only real people, and me differently', () => {
    expect(mentionTokens('hi @bob and @me and @nobody', ['bob', 'me'], 'me')).toEqual([
      { text: 'hi ' },
      { text: '@bob', mention: 'other' },
      { text: ' and ' },
      { text: '@me', mention: 'me' },
      { text: ' and @nobody' },
    ])
  })
  it('leaves text without mentions as one piece', () => {
    expect(mentionTokens('nothing here', ['bob'], 'me')).toEqual([{ text: 'nothing here' }])
  })
})

describe('mention typing', () => {
  it('sees the @word being typed at the caret', () => {
    expect(mentionQuery('hello @bo', 9)).toEqual({ start: 6, query: 'bo' })
    expect(mentionQuery('@', 1)).toEqual({ start: 0, query: '' })
  })
  it('is not fooled by emails or finished words', () => {
    expect(mentionQuery('mail me@ex', 10)).toBeNull()
    expect(mentionQuery('hello @bob there', 16)).toBeNull()
    expect(mentionQuery('no at sign', 5)).toBeNull()
  })
  it('replaces the typed part with the full name and a space', () => {
    expect(applyMention('hello @bo', 6, 9, 'bobby')).toEqual({ text: 'hello @bobby ', caret: 13 })
    expect(applyMention('@b rest', 0, 2, 'bob')).toEqual({ text: '@bob  rest', caret: 5 })
  })
})

it('knows image file names', () => {
  expect(isImageName('Photo.JPG')).toBe(true)
  expect(isImageName('a.png')).toBe(true)
  expect(isImageName('notes.pdf')).toBe(false)
  expect(isImageName('png')).toBe(false)
})
