import { afterEach, describe, expect, it, vi } from 'vitest';
import { getMicrosoftMailBox } from './api.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('mail inbox API', () => {
  const message = {
    id: 'one', from: 'Sender', fromAddress: 'sender@example.com', subject: 'Hi', preview: 'Plain text',
    date: null, unread: true, url: '',
  };

  it('copies the address and preview but not any extra fields', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ unread: 1, messages: [{ ...message, extra: 'discard' }] })));
    expect(await getMicrosoftMailBox()).toEqual({ unread: 1, messages: [message] });
  });

  it.each(['preview', 'fromAddress'])('rejects a server response missing %s', async (field) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ unread: 1, messages: [{ ...message, [field]: undefined }] })));
    await expect(getMicrosoftMailBox()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });
});
