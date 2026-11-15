import { expect, it } from 'vitest';
import { greeting } from './greeting.ts';

it.each([
  [0, '고요한 새벽이에요.'],
  [4, '고요한 새벽이에요.'],
  [5, '좋은 아침이에요.'],
  [11, '좋은 아침이에요.'],
  [12, '좋은 오후 보내세요.'],
  [17, '좋은 오후 보내세요.'],
  [18, '편안한 저녁이에요.'],
  [21, '편안한 저녁이에요.'],
  [22, '오늘도 수고했어요. 좋은 밤 되세요.'],
  [23, '오늘도 수고했어요. 좋은 밤 되세요.'],
])('greets the local hour %i', (hour, expected) => {
  expect(greeting(Number(hour))).toBe(expected);
});
