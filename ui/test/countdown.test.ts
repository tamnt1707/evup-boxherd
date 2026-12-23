import { describe, expect, it } from 'vitest';
import { countdown, untilNextSecond } from '../src/lib/format';

const end = Date.parse('2026-01-01T00:10:00.400Z');
const until = new Date(end).toISOString();

describe('countdown', () => {
  it('shows each second until it has fully passed', () => {
    expect(countdown(until, end - 600_000)).toBe('10:00');
    expect(countdown(until, end - 599_001)).toBe('10:00');
    expect(countdown(until, end - 599_000)).toBe('9:59');
    expect(countdown(until, end - 1)).toBe('0:01');
    expect(countdown(until, end + 5_000)).toBe('0:00');
  });

  it('knows when the shown figure changes next', () => {
    for (const left of [600_000, 599_400, 1_001, 1]) {
      const now = end - left;
      const wait = untilNextSecond(until, now);
      expect(countdown(until, now + wait - 1)).toBe(countdown(until, now));
      expect(countdown(until, now + wait)).not.toBe(countdown(until, now));
    }
  });
});
