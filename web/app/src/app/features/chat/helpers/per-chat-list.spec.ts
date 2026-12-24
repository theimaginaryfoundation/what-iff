import { PerChatList } from './per-chat-list';

describe('PerChatList', () => {
  it('keeps one list per chat', () => {
    const list = new PerChatList<string>();
    list.update('a', current => [...current, 'one']);
    list.update('b', current => [...current, 'two']);
    list.update('a', current => [...current, 'three']);

    expect(list.for('a')).toEqual(['one', 'three']);
    expect(list.for('b')).toEqual(['two']);
    list.update('a', () => []);
    expect(list.for('a')).toEqual([]);
    expect(list.for('b')).toEqual(['two']);
  });

  it('is empty without a chat, always as the same array', () => {
    const list = new PerChatList<string>();
    expect(list.for(null)).toEqual([]);
    expect(list.for(null)).toBe(list.for('unknown'));
  });
});
