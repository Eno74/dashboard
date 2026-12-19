import { describe, expect, it } from 'vitest';
import { customApiFailure } from './api.ts';

describe('customApiFailure', () => {
  it('names the upstream cause the server reported', () => {
    expect(customApiFailure(502, 'refused')).toBe('연결이 거부되었습니다.');
    expect(customApiFailure(502, 'status-401')).toBe('API가 HTTP 401을(를) 반환했습니다.');
    expect(customApiFailure(429, null)).toBe('요청이 많아 잠시 뒤에 다시 가져옵니다.');
  });

  it('leaves unknown causes to the generic server error', () => {
    expect(customApiFailure(502, null)).toBeUndefined();
    expect(customApiFailure(502, 'something-new')).toBeUndefined();
    expect(customApiFailure(500, 'refused')).toBeUndefined();
  });
});
