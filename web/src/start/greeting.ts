/** Greeting for the user's local hour; boundaries update with the clock. */
export function greeting(hour: number): string {
  if (hour < 5) return '고요한 새벽이에요.';
  if (hour < 12) return '좋은 아침이에요.';
  if (hour < 18) return '좋은 오후 보내세요.';
  if (hour < 22) return '편안한 저녁이에요.';
  return '오늘도 수고했어요. 좋은 밤 되세요.';
}
